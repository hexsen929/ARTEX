package proxypool

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func nativeHTTPFixture(t *testing.T, id string, down *atomic.Bool) Node {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "http://health.fixture.invalid/probe" || r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("fixture-user:fixture-password")) {
			http.Error(w, "unexpected proxy request", http.StatusProxyAuthRequired)
			return
		}
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	return Node{ID: id, Type: "http", Server: u.Hostname(), Port: port, Username: "fixture-user", Password: "fixture-password"}
}

func TestNativeHTTPPoolRequiresNoExecutableAndKeepsFailClosedSelection(t *testing.T) {
	var firstDown, secondDown atomic.Bool
	first := nativeHTTPFixture(t, "first", &firstDown)
	second := nativeHTTPFixture(t, "second", &secondDown)
	var mu sync.Mutex
	endpoint := ""
	failSave := false
	m, err := New(context.Background(), t.TempDir(), func(raw string) error { mu.Lock(); endpoint = raw; mu.Unlock(); return nil }, func(context.Context, Config) error {
		if failSave {
			return errors.New("synthetic persistence failure")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c := DefaultConfig()
	c.Enabled, c.Auto = true, true
	c.HealthURL = "http://health.fixture.invalid/probe"
	c.Nodes = []Node{first, second}
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if s := m.Snapshot(); !s.Enabled || s.Backend != "native" || s.State != "ready" || s.CurrentID != first.ID || m.process.cmd != nil {
		t.Fatalf("native runtime was not selected: %+v", s)
	}
	mu.Lock()
	initialEndpoint := endpoint
	mu.Unlock()
	u, _ := url.Parse(initialEndpoint)
	if u.Host != net.JoinHostPort(first.Server, strconv.Itoa(first.Port)) || u.User.Username() != first.Username {
		t.Fatal("selected route lost the endpoint or proxy authentication")
	}
	if err = m.Control(context.Background(), "pin", second.ID); err != nil {
		t.Fatal(err)
	}
	secondDown.Store(true)
	if err = m.Check(context.Background()); !errors.Is(err, ErrExhausted) {
		t.Fatalf("unhealthy fixed member: %v", err)
	}
	mu.Lock()
	blockedEndpoint := endpoint
	mu.Unlock()
	if blockedEndpoint != m.denyEndpoint || m.Snapshot().CurrentID != "" {
		t.Fatal("an unhealthy fixed member fell back to another route")
	}
	if err = m.Control(context.Background(), "unpin", ""); err != nil || m.Snapshot().CurrentID != first.ID {
		t.Fatalf("healthy first member was not restored: %v", err)
	}
	failSave = true
	c.Nodes = []Node{second}
	if err = m.Configure(context.Background(), c); err == nil {
		t.Fatal("failed persistence was accepted")
	}
	mu.Lock()
	retainedEndpoint := endpoint
	mu.Unlock()
	if retainedEndpoint != initialEndpoint || m.Snapshot().CurrentID != first.ID || len(m.Config().Nodes) != 2 {
		t.Fatal("failed edit changed the working egress or membership")
	}
	failSave = false
	firstDown.Store(true)
	if err = m.Check(context.Background()); !errors.Is(err, ErrExhausted) {
		t.Fatalf("exhaustion returned %v", err)
	}
	mu.Lock()
	blockedEndpoint = endpoint
	mu.Unlock()
	if blockedEndpoint != m.denyEndpoint || m.Snapshot().State != "exhausted" {
		t.Fatal("native exhaustion did not install the rejecting route")
	}
	firstDown.Store(false)
	if err = m.Check(context.Background()); err != nil || m.Snapshot().CurrentID != first.ID {
		t.Fatalf("native recovery failed: %v", err)
	}
	c = m.Config()
	c.Enabled = false
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	disabledEndpoint := endpoint
	mu.Unlock()
	if disabledEndpoint != "" || m.Snapshot().Enabled {
		t.Fatal("explicitly disabling the pool did not restore the prior global route")
	}
}

func TestNativeSOCKS5HealthUsesProxyAuthenticationAndRemoteDNS(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	observed := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			observed <- "accept failed"
			return
		}
		defer conn.Close()
		read := func(size int) []byte {
			b := make([]byte, size)
			if _, err := io.ReadFull(conn, b); err != nil {
				return nil
			}
			return b
		}
		header := read(2)
		if len(header) != 2 || header[0] != 5 || read(int(header[1])) == nil {
			observed <- "invalid SOCKS greeting"
			return
		}
		_, _ = conn.Write([]byte{5, 2})
		auth := read(2)
		if len(auth) != 2 || auth[0] != 1 || string(read(int(auth[1]))) != "fixture-user" {
			observed <- "missing proxy username"
			return
		}
		size := read(1)
		if len(size) != 1 || string(read(int(size[0]))) != "fixture-password" {
			observed <- "missing proxy password"
			return
		}
		_, _ = conn.Write([]byte{1, 0})
		request := read(4)
		if len(request) != 4 || request[0] != 5 || request[1] != 1 || request[3] != 3 {
			observed <- "proxy did not receive a hostname CONNECT"
			return
		}
		size = read(1)
		if len(size) != 1 || string(read(int(size[0]))) != "health.fixture.invalid" || read(2) == nil {
			observed <- "wrong SOCKS destination"
			return
		}
		_, _ = conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
		r, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil || r.URL.Path != "/probe" {
			observed <- "missing HTTP health request"
			return
		}
		_ = r.Body.Close()
		_, _ = fmt.Fprint(conn, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
		observed <- "ok"
	}()
	c := DefaultConfig()
	c.Enabled = true
	c.HealthURL = "http://health.fixture.invalid/probe"
	c.Nodes = []Node{{ID: "socks", Type: "socks5", Server: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Username: "fixture-user", Password: "fixture-password"}}
	m, err := New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if result := <-observed; result != "ok" || m.Snapshot().CurrentID != "socks" {
		t.Fatalf("SOCKS5 authenticated health request: %s, state %+v", result, m.Snapshot())
	}
}

func TestNativeHTTPSProxyNeverSkipsCertificateValidation(t *testing.T) {
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer proxy.Close()
	u, _ := url.Parse(proxy.URL)
	port, _ := strconv.Atoi(u.Port())
	c := DefaultConfig()
	c.Enabled = true
	c.HealthURL = "http://health.fixture.invalid/probe"
	c.Nodes = []Node{{ID: "tls", Type: "http", TLS: true, Server: u.Hostname(), Port: port}}
	var endpoint string
	m, err := New(context.Background(), t.TempDir(), func(raw string) error { endpoint = raw; return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().CurrentID != "" || endpoint != m.denyEndpoint {
		t.Fatal("untrusted HTTPS proxy certificate became an eligible route")
	}
	if got := nativeNodeURL(c.Nodes[0], "fixture").Scheme; got != "https" {
		t.Fatalf("HTTPS proxy was downgraded to %s", got)
	}
}

func TestNativeGatewaySessionIdentityRemainsStickyUntilRotation(t *testing.T) {
	c := DefaultConfig()
	c.Nodes = []Node{{ID: "gateway", Type: "http", Server: "gateway.example", Port: 3128, Country: "us", Username: "country-{country}-session-{session}", Password: "fixture-password"}}
	p, err := launchNative(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer p.stop()
	if err = p.selectNode(context.Background(), "gateway"); err != nil {
		t.Fatal(err)
	}
	first := p.endpoint
	if err = p.selectNode(context.Background(), "gateway"); err != nil || first != p.endpoint {
		t.Fatal("gateway identity changed without rotation")
	}
	if err = p.renewSession(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if err = p.selectNode(context.Background(), "gateway"); err != nil || first == p.endpoint || strings.Contains(p.endpoint, "{session}") {
		t.Fatal("gateway rotation did not renew its identity")
	}
}
