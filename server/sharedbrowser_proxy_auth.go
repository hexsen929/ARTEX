package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hexsen929/openai/db"
	socksproxy "golang.org/x/net/proxy"
)

// browserProxyBridge is a browser-lifetime loopback forwarder. Chromium cannot
// authenticate --proxy-server URLs, and handling Fetch.authRequired would share
// request-interception state with the independent browser MCP clients. The bridge
// instead authenticates only its configured upstream; origin authentication and
// every CDP Fetch session are left untouched. Credentials never enter argv, MCP
// rows, protocol events or browser logs.
type browserProxyBridge struct {
	upstream  *url.URL
	addr      string
	ln        net.Listener
	srv       *http.Server
	transport *http.Transport
	parent    context.Context

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}
	done   chan struct{}
}

func browserLaunchProxy(ctx context.Context, raw string) (string, *browserProxyBridge, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil, nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", nil, errors.New("invalid shared browser proxy address")
	}
	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return "", nil, errors.New("unsupported shared browser proxy scheme")
	}
	if port := u.Port(); port != "" {
		value, err := strconv.Atoi(port)
		if err != nil || value <= 0 || value > 65535 {
			return "", nil, errors.New("invalid shared browser proxy port")
		}
	}
	// A proxy address is not a request URL. Strip unrelated path/query material
	// before building a browser argument, including for unauthenticated proxies.
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "", "", "", ""
	if u.User == nil {
		return u.String(), nil, nil
	}
	bridge, err := newBrowserProxyBridge(ctx, u)
	if err != nil {
		return "", nil, err
	}
	return "http://" + bridge.addr, bridge, nil
}

func newBrowserProxyBridge(ctx context.Context, upstream *url.URL) (*browserProxyBridge, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("cannot open the shared browser proxy bridge")
	}
	copyURL := *upstream
	p := &browserProxyBridge{upstream: &copyURL, parent: ctx, ln: ln, addr: ln.Addr().String(), conns: map[net.Conn]struct{}{}, done: make(chan struct{})}
	p.transport = &http.Transport{
		Proxy: http.ProxyURL(&copyURL), DialContext: p.dialUpstream,
		ForceAttemptHTTP2: false, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 30 * time.Second,
		MaxIdleConns: 16, MaxIdleConnsPerHost: 4,
	}
	p.srv = &http.Server{Handler: p, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 1 << 20,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnState: func(conn net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				p.track(conn)
			case http.StateClosed:
				p.untrack(conn)
			}
		},
	}
	go func() { _ = p.srv.Serve(ln) }()
	go func() {
		select {
		case <-ctx.Done():
			p.Close()
		case <-p.done:
		}
	}()
	return p, nil
}

func (p *browserProxyBridge) track(conn net.Conn) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = conn.Close()
		return false
	}
	p.conns[conn] = struct{}{}
	p.mu.Unlock()
	return true
}

func (p *browserProxyBridge) untrack(conn net.Conn) {
	p.mu.Lock()
	delete(p.conns, conn)
	p.mu.Unlock()
}

func (p *browserProxyBridge) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	conns := make([]net.Conn, 0, len(p.conns))
	for conn := range p.conns {
		conns = append(conns, conn)
	}
	p.conns = map[net.Conn]struct{}{}
	close(p.done)
	p.mu.Unlock()
	_ = p.srv.Close()
	p.transport.CloseIdleConnections()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func (p *browserProxyBridge) upstreamAddress() string {
	port := p.upstream.Port()
	if port == "" {
		switch p.upstream.Scheme {
		case "https":
			port = "443"
		case "socks5":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(p.upstream.Hostname(), port)
}

type browserProxyTrackedConn struct {
	net.Conn
	p    *browserProxyBridge
	once sync.Once
}

func (c *browserProxyTrackedConn) Close() error {
	var err error
	c.once.Do(func() { c.p.untrack(c.Conn); err = c.Conn.Close() })
	return err
}

func (c *browserProxyTrackedConn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return nil
}

// This is the only TCP dial used by the HTTP transport and SOCKS dialer. Never
// accept the transport's target address as an opportunity to fall back direct.
func (p *browserProxyBridge) dialUpstream(ctx context.Context, network, address string) (net.Conn, error) {
	if address != p.upstreamAddress() {
		return nil, errors.New("shared browser proxy refused a direct connection")
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, errors.New("shared browser upstream proxy is unavailable")
	}
	if !p.track(conn) {
		return nil, errors.New("shared browser proxy bridge is closed")
	}
	return &browserProxyTrackedConn{Conn: conn, p: p}, nil
}

type browserProxyDialer struct{ p *browserProxyBridge }

func (d browserProxyDialer) Dial(network, address string) (net.Conn, error) {
	return d.p.dialUpstream(d.p.parent, network, address)
}
func (d browserProxyDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return d.p.dialUpstream(ctx, network, address)
}

type browserProxyBufferedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *browserProxyBufferedConn) Read(data []byte) (int, error) { return c.reader.Read(data) }
func (c *browserProxyBufferedConn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return nil
}

func validBrowserTunnelTarget(target string) bool {
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" || strings.ContainsAny(host, "\r\n\t /\\?#@") {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

func (p *browserProxyBridge) openTunnel(ctx context.Context, target string) (net.Conn, error) {
	if !validBrowserTunnelTarget(target) {
		return nil, errors.New("invalid browser tunnel target")
	}
	if p.upstream.Scheme == "socks5" {
		var auth *socksproxy.Auth
		if p.upstream.User != nil {
			password, _ := p.upstream.User.Password()
			auth = &socksproxy.Auth{User: p.upstream.User.Username(), Password: password}
		}
		dialer, err := socksproxy.SOCKS5("tcp", p.upstreamAddress(), auth, browserProxyDialer{p: p})
		if err != nil {
			return nil, errors.New("cannot configure the shared browser SOCKS proxy")
		}
		contextDialer, ok := dialer.(socksproxy.ContextDialer)
		if !ok {
			return nil, errors.New("shared browser SOCKS proxy does not support cancellation")
		}
		conn, err := contextDialer.DialContext(ctx, "tcp", target)
		if err != nil {
			return nil, errors.New("shared browser upstream proxy refused the tunnel")
		}
		return conn, nil
	}
	conn, err := p.dialUpstream(ctx, "tcp", p.upstreamAddress())
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()
	deadline, hasDeadline := ctx.Deadline()
	if hasDeadline {
		_ = conn.SetDeadline(deadline)
	}
	if p.upstream.Scheme == "https" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: p.upstream.Hostname(), MinVersion: tls.VersionTLS12})
		if err = tlsConn.HandshakeContext(ctx); err != nil {
			return nil, errors.New("shared browser upstream proxy TLS failed")
		}
		conn = tlsConn
	}
	request := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	if p.upstream.User != nil {
		password, _ := p.upstream.User.Password()
		request.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(p.upstream.User.Username()+":"+password)))
	}
	if request.Write(conn) != nil {
		return nil, errors.New("shared browser upstream proxy handshake failed")
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil || response.StatusCode != http.StatusOK {
		return nil, errors.New("shared browser upstream proxy refused the tunnel")
	}
	_ = conn.SetDeadline(time.Time{})
	ok = true
	return &browserProxyBufferedConn{Conn: conn, reader: reader}, nil
}

func browserProxyStripHopHeaders(header http.Header) {
	for _, connection := range header.Values("Connection") {
		for _, name := range strings.Split(connection, ",") {
			header.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection", "TE", "Trailer", "Transfer-Encoding", "Upgrade"} {
		header.Del(name)
	}
}

func (p *browserProxyBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.connect(w, r)
		return
	}
	if !r.URL.IsAbs() || (r.URL.Scheme != "http" && r.URL.Scheme != "https") {
		http.Error(w, "absolute browser proxy URL required", http.StatusBadRequest)
		return
	}
	request := r.Clone(r.Context())
	request.RequestURI = ""
	request.Header = r.Header.Clone()
	upgrade := strings.EqualFold(request.Header.Get("Upgrade"), "websocket")
	browserProxyStripHopHeaders(request.Header)
	if upgrade {
		request.Header.Set("Connection", "Upgrade")
		request.Header.Set("Upgrade", "websocket")
	}
	response, err := p.transport.RoundTrip(request)
	if err != nil {
		http.Error(w, "shared browser upstream proxy request failed", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusProxyAuthRequired {
		http.Error(w, "shared browser upstream proxy rejected authentication", http.StatusBadGateway)
		return
	}
	if response.StatusCode == http.StatusSwitchingProtocols {
		stream, ok := response.Body.(io.ReadWriteCloser)
		if !ok || !upgrade {
			http.Error(w, "invalid browser proxy upgrade", http.StatusBadGateway)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "browser proxy upgrade unavailable", http.StatusBadGateway)
			return
		}
		client, buffered, err := hijacker.Hijack()
		if err != nil {
			return
		}
		defer p.untrack(client)
		defer client.Close()
		headers := response.Header.Clone()
		browserProxyStripHopHeaders(headers)
		headers.Set("Connection", "Upgrade")
		headers.Set("Upgrade", "websocket")
		if _, err = fmt.Fprint(buffered, "HTTP/1.1 101 Switching Protocols\r\n"); err != nil {
			return
		}
		if headers.Write(buffered) != nil {
			return
		}
		if _, err = fmt.Fprint(buffered, "\r\n"); err != nil || buffered.Flush() != nil {
			return
		}
		browserProxyRelay(r.Context(), client, buffered, stream)
		return
	}
	browserProxyStripHopHeaders(response.Header)
	for key, values := range response.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, response.Body)
}

func (p *browserProxyBridge) connect(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	upstream, err := p.openTunnel(ctx, r.Host)
	cancel()
	if err != nil {
		http.Error(w, "shared browser upstream proxy tunnel failed", http.StatusBadGateway)
		return
	}
	defer upstream.Close()
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "browser proxy tunnel unavailable", http.StatusBadGateway)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer p.untrack(client)
	defer client.Close()
	if _, err = fmt.Fprint(buffered, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil || buffered.Flush() != nil {
		return
	}
	browserProxyRelay(r.Context(), client, buffered, upstream)
}

// Preserve a short half-close grace period for a final response, then release
// both directions. Closing the browser or parent context also aborts idle and
// hijacked tunnels, which http.Server.Close alone does not reclaim.
func browserProxyRelay(ctx context.Context, client net.Conn, reader io.Reader, upstream io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	halfClose := func(writer io.Writer) {
		if half, ok := writer.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		}
	}
	go func() { _, _ = io.Copy(upstream, reader); halfClose(upstream); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); halfClose(client); done <- struct{}{} }()
	select {
	case <-done:
	case <-ctx.Done():
		_ = client.Close()
		_ = upstream.Close()
		<-done
	}
	grace := time.NewTimer(2 * time.Second)
	defer grace.Stop()
	select {
	case <-done:
	case <-ctx.Done():
	case <-grace.C:
	}
	_ = client.Close()
	_ = upstream.Close()
}

// InvalidateProxy terminates existing sockets as soon as the selected egress
// changes. It deliberately overrides operator/agent leases: continuing on an old
// direct connection after the operator enables the pool would bypass that pool.
func (b *sharedBrowser) InvalidateProxy() {
	if b == nil {
		return
	}
	b.launchMu.Lock()
	b.stopLocked()
	b.mu.Lock()
	b.proxy = ""
	b.launchConfig.Proxy = ""
	b.pages = map[string]*sbPage{}
	b.sessions = map[string]string{}
	b.captcha = map[string]sbCaptcha{}
	b.viewed, b.castSess, b.pinned = "", "", false
	b.operator = false
	b.operatorSince = time.Time{}
	b.lease = sbLease{}
	b.last = nil
	b.mu.Unlock()
	b.launchMu.Unlock()
	b.broadcastStatus()
}

// A failed shared-browser launch must not turn an explicitly proxied run into
// a new private/direct browser. The seeded row is also checked when the shared
// feature is disabled; its redacted endpoint still proves routing is required.
func browserMCPFallbackBlocked(browser *sharedBrowser, server *db.MCPServer, all []*db.MCPServer) bool {
	if !isSharedBrowserMCP(server) {
		return false
	}
	if browser != nil && browser.cfg.RuntimeProxy != nil {
		if raw, _ := browser.cfg.RuntimeProxy(); strings.TrimSpace(raw) != "" {
			return true
		}
	}
	for _, candidate := range all {
		if candidate != nil && candidate.Enabled && candidate.Name == browserMCPName && browserMCPAdapter(candidate) == sharedBrowserPlaywright {
			proxy, _ := browserMCPProxy(jsonStrSlice(candidate.Args), jsonStrMap(candidate.Env))
			if strings.TrimSpace(proxy) != "" {
				return true
			}
		}
	}
	return false
}

// Proxy mode belongs to the runtime. A configured cloak engine may contribute
// fingerprint flags, but cannot replace the pool with direct/PAC autodetection.
func browserProxyExtraArgs(args []string) []string {
	clean := sharedBrowserExtraArgs(args)
	out := make([]string, 0, len(clean))
	for i := 0; i < len(clean); i++ {
		name, _, hasValue := strings.Cut(clean[i], "=")
		switch name {
		case "--no-proxy-server", "--proxy-auto-detect":
			continue
		case "--proxy-pac-url":
			if !hasValue {
				i++
			}
			continue
		}
		out = append(out, clean[i])
	}
	return out
}
