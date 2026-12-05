package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
)

func browserAuthProxyFixture(t *testing.T, count *atomic.Int32) string {
	t.Helper()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("browser-user:synthetic-proxy-password"))
	direct := &http.Transport{Proxy: nil}
	t.Cleanup(direct.CloseIdleConnections)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != want {
			w.Header().Set("Proxy-Authenticate", `Basic realm="proxy fixture"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		count.Add(1)
		if r.Method == http.MethodConnect {
			target, err := net.DialTimeout("tcp", r.Host, time.Second)
			if err != nil {
				http.Error(w, "fixture tunnel", 502)
				return
			}
			defer target.Close()
			client, buffered, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer client.Close()
			_, _ = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
			if buffered.Flush() != nil {
				return
			}
			browserProxyRelay(r.Context(), client, buffered, target)
			return
		}
		request := r.Clone(r.Context())
		request.RequestURI = ""
		request.Header = r.Header.Clone()
		request.Header.Del("Proxy-Authorization")
		response, err := direct.RoundTrip(request)
		if err != nil {
			http.Error(w, "fixture request", 502)
			return
		}
		defer response.Body.Close()
		for key, values := range response.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	}))
	t.Cleanup(upstream.Close)
	u, _ := url.Parse(upstream.URL)
	u.User = url.UserPassword("browser-user", "synthetic-proxy-password")
	return u.String()
}

func browserBridgeClient(t *testing.T, ctx context.Context, raw string, tlsConfig *tls.Config) (*http.Client, *browserProxyBridge, string) {
	t.Helper()
	endpoint, bridge, err := browserLaunchProxy(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if bridge == nil {
		t.Fatal("authenticated upstream did not create a bridge")
	}
	t.Cleanup(bridge.Close)
	proxyURL, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: tlsConfig}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 5 * time.Second}, bridge, endpoint
}

func TestSharedBrowserProxyAuthenticationAndOriginChallenge(t *testing.T) {
	var count atomic.Int32
	raw := browserAuthProxyFixture(t, &count)
	var originRequests atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originRequests.Add(1)
		if value := r.Header.Get("Proxy-Authorization"); value != "" {
			t.Errorf("proxy credentials leaked to origin")
		}
		if strings.Contains(r.Header.Get("Authorization"), "synthetic-proxy-password") {
			t.Error("origin challenge received proxy credentials")
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="origin fixture"`)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "origin authentication is separate")
	}))
	defer origin.Close()
	client, _, endpoint := browserBridgeClient(t, context.Background(), raw, nil)
	request, _ := http.NewRequest(http.MethodGet, origin.URL, nil)
	request.Header.Set("Proxy-Authorization", "must-not-forward-client-supplied-proxy-auth")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusUnauthorized || response.Header.Get("WWW-Authenticate") == "" || !strings.Contains(string(body), "origin authentication") {
		t.Fatalf("origin challenge changed: %d %s", response.StatusCode, body)
	}
	if count.Load() != 1 || originRequests.Load() != 1 {
		t.Fatalf("unexpected proxy/origin counts: %d/%d", count.Load(), originRequests.Load())
	}
	args := strings.Join(sharedBrowserArgs("synthetic-profile", endpoint, "", "linux"), " ")
	if strings.Contains(args, "browser-user") || strings.Contains(args, "synthetic-proxy-password") || strings.Contains(args, "@") {
		t.Fatal("proxy credentials leaked to Chromium arguments")
	}
	if !strings.Contains(args, "--proxy-bypass-list=<-loopback>") {
		t.Fatal("Chromium would bypass the configured proxy for loopback targets")
	}
}

func TestSharedBrowserAuthenticatedProxyCONNECT(t *testing.T) {
	var count atomic.Int32
	raw := browserAuthProxyFixture(t, &count)
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("proxy credentials leaked through CONNECT")
		}
		_, _ = io.WriteString(w, "synthetic TLS target via authenticated proxy")
	}))
	defer origin.Close()
	roots := x509.NewCertPool()
	roots.AddCert(origin.Certificate())
	client, _, _ := browserBridgeClient(t, context.Background(), raw, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12})
	response, err := client.Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || !strings.Contains(string(body), "synthetic TLS target") || count.Load() != 1 {
		t.Fatalf("CONNECT failed: %d %s %v, upstream=%d", response.StatusCode, body, err, count.Load())
	}
}

func TestSharedBrowserProxyNeverFallsBackDirectAndRedactsFailures(t *testing.T) {
	var targetRequests atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetRequests.Add(1) }))
	defer origin.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusProxyAuthRequired) }))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	u.User = url.UserPassword("browser-user", "synthetic-proxy-password")
	client, bridge, _ := browserBridgeClient(t, context.Background(), u.String(), nil)
	response, err := client.Get(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 502 || targetRequests.Load() != 0 {
		t.Fatalf("proxy authentication rejection bypassed upstream: %d requests=%d", response.StatusCode, targetRequests.Load())
	}
	if strings.Contains(string(body), "browser-user") || strings.Contains(string(body), "synthetic-proxy-password") {
		t.Fatal("credentials leaked in browser error")
	}
	if conn, err := bridge.dialUpstream(context.Background(), "tcp", strings.TrimPrefix(origin.URL, "http://")); err == nil {
		conn.Close()
		t.Fatal("bridge allowed a direct origin dial")
	}
	for _, raw := range []string{"http://u:synthetic-proxy-password@%", "ftp://u:synthetic-proxy-password@example.test", "http://u:synthetic-proxy-password@example.test:99999"} {
		_, p, err := browserLaunchProxy(context.Background(), raw)
		if p != nil {
			p.Close()
		}
		if err == nil || strings.Contains(err.Error(), "synthetic-proxy-password") {
			t.Fatalf("invalid proxy failed to produce a redacted error: %v", err)
		}
	}
}

func TestSharedBrowserProxyClosesHijackedTunnelsOnCancellation(t *testing.T) {
	var count atomic.Int32
	raw := browserAuthProxyFixture(t, &count)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, bridge, err := browserLaunchProxy(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	client, err := net.DialTimeout("tcp", bridge.addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(4 * time.Second))
	_, _ = io.WriteString(client, "CONNECT "+listener.Addr().String()+" HTTP/1.1\r\nHost: "+listener.Addr().String()+"\r\n\r\n")
	response, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodConnect})
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("CONNECT setup: %v %+v", err, response)
	}
	var target net.Conn
	select {
	case target = <-accepted:
	case <-time.After(time.Second):
		t.Fatal("proxy never reached fixture target")
	}
	defer target.Close()
	cancel()
	select {
	case <-bridge.done:
	case <-time.After(time.Second):
		t.Fatal("bridge did not stop on parent cancellation")
	}
	one := make([]byte, 1)
	if _, err = client.Read(one); err == nil {
		t.Fatal("hijacked browser connection survived cancellation")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("browser socket timed out instead of closing on cancellation")
	}
	_ = target.SetReadDeadline(time.Now().Add(4 * time.Second))
	if _, err = target.Read(one); err == nil {
		t.Fatal("upstream target tunnel survived cancellation")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("upstream socket timed out instead of closing on cancellation")
	}
}

func TestSharedBrowserLiveProxyOverridesStaleMCPRows(t *testing.T) {
	for _, live := range []string{"", "http://browser-user:synthetic-proxy-password@127.0.0.1:17891"} {
		b := fakeRunningWithConfig(sharedBrowserConfig{RuntimeProxy: func() (string, string) { return live, "" }})
		b.profileScope = "task-7"
		b.proxy = live
		if err := b.ensureWithLaunch(context.Background(), "task-7", sharedBrowserLaunchOptions{Proxy: "http://stale.invalid:7890"}, ""); err != nil {
			t.Fatalf("live proxy was not authoritative, including empty/direct: %v", err)
		}
	}
}

func TestSharedBrowserProxyFailureBlocksKnownPrivateFallbacks(t *testing.T) {
	proxied := newSharedBrowser(context.Background(), sharedBrowserConfig{RuntimeProxy: func() (string, string) { return "http://u:secret@127.0.0.1:17891", "" }})
	seeded := adapterFixture("browser", "playwright-mcp", "--proxy-server", "http://127.0.0.1:17891")
	for _, server := range []*db.MCPServer{seeded, adapterFixture("browser-cloak", "playwright-mcp"), adapterFixture("js-reverse", "js-reverse-mcp"), adapterFixture("jshook", "jshook")} {
		if !browserMCPFallbackBlocked(proxied, server, nil) || !browserMCPFallbackBlocked(nil, server, []*db.MCPServer{seeded}) {
			t.Fatalf("private browser could bypass configured egress for %s", server.Name)
		}
		if browserMCPFallbackBlocked(nil, server, nil) {
			t.Fatalf("unproxied existing fallback changed for %s", server.Name)
		}
	}
	if browserMCPFallbackBlocked(proxied, adapterFixture("custom", "custom-mcp"), []*db.MCPServer{seeded}) {
		t.Fatal("unrelated custom MCP was blocked")
	}
}

func TestSharedBrowserConfiguredFlagsCannotOverrideRuntimeProxy(t *testing.T) {
	args := browserProxyExtraArgs([]string{
		"--fingerprint=1234", "--no-proxy-server", "--proxy-auto-detect",
		"--proxy-pac-url", "file:///synthetic/direct.pac", "--proxy-pac-url=https://synthetic.invalid/direct.pac",
		"--proxy-server", "direct://", "--proxy-bypass-list=*",
	})
	if len(args) != 1 || args[0] != "--fingerprint=1234" {
		t.Fatalf("configured flags overrode server-owned proxy routing: %v", args)
	}
}
