package proxypool

import (
	"context"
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
)

// nativePool selects an existing proxy endpoint; it never binds a public
// listener, spawns a process, or falls back to a direct transport. The manager's
// rejecting endpoint remains the route while no member has passed its probe.
type nativePool struct {
	mu      sync.RWMutex
	nodes   []Node
	session string
	done    chan struct{}
	cancel  context.CancelFunc
}

func launchNative(ctx context.Context, c Config) (*coreProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	session, err := randomToken()
	if err != nil {
		return nil, errors.New("cannot create proxy gateway session")
	}
	child, cancel := context.WithCancel(ctx)
	n := &nativePool{nodes: append([]Node{}, c.Nodes...), session: session, done: make(chan struct{}), cancel: cancel}
	go func() { <-child.Done(); close(n.done) }()
	return &coreProcess{native: n, done: n.done, started: time.Now()}, nil
}

func nativeNodeURL(n Node, session string) *url.URL {
	scheme := n.Type
	if scheme == "http" && n.TLS {
		scheme = "https"
	}
	u := &url.URL{Scheme: scheme, Host: net.JoinHostPort(n.Server, strconv.Itoa(n.Port))}
	if n.Username != "" || n.Password != "" {
		replace := strings.NewReplacer("{country}", n.Country, "{session}", session)
		u.User = url.UserPassword(replace.Replace(n.Username), replace.Replace(n.Password))
	}
	return u
}

func (n *nativePool) selectNode(ctx context.Context, id string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	n.mu.RLock()
	defer n.mu.RUnlock()
	select {
	case <-n.done:
		return "", errors.New("native proxy runtime is closed")
	default:
	}
	if id == "" {
		return "", nil
	}
	for _, node := range n.nodes {
		if node.ID == id && !node.Disabled {
			return nativeNodeURL(node, n.session).String(), nil
		}
	}
	return "", errors.New("proxy node does not exist or is disabled")
}

func (n *nativePool) renewSession(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	session, err := randomToken()
	if err != nil {
		return errors.New("cannot renew proxy gateway session")
	}
	n.mu.Lock()
	n.session = session
	n.mu.Unlock()
	return nil
}

func (n *nativePool) delay(ctx context.Context, node Node, c Config) (int, error) {
	n.mu.RLock()
	u := nativeNodeURL(node, n.session)
	n.mu.RUnlock()
	transport := &http.Transport{
		Proxy:                 http.ProxyURL(u),
		DialContext:           (&net.Dialer{Timeout: time.Duration(c.HealthTimeoutMS) * time.Millisecond}).DialContext,
		TLSHandshakeTimeout:   time.Duration(c.HealthTimeoutMS) * time.Millisecond,
		ResponseHeaderTimeout: time.Duration(c.HealthTimeoutMS) * time.Millisecond,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   time.Duration(c.HealthTimeoutMS) * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.HealthURL, nil)
	if err != nil {
		return 0, errors.New("invalid proxy health-check URL")
	}
	req.Header.Set("User-Agent", "OpenAI-ProxyPool/1.0")
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		// A url.Error contains the proxy URL and may include credentials. The
		// manager records only success/failure and this fixed diagnostic.
		return 0, errors.New("proxy health request failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return 0, fmt.Errorf("proxy health endpoint returned HTTP %d", resp.StatusCode)
	}
	return int(time.Since(started).Milliseconds()), nil
}

func (n *nativePool) stop() {
	n.cancel()
	<-n.done
}
