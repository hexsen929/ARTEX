package server

import (
	"net/url"
	"testing"
)

func TestManagedProxyOverlayPreservesSavedProxy(t *testing.T) {
	m := &Manager{globalProxy: "http://saved.example:8080"}
	const pool = "http://pool-user:private-password@127.0.0.1:17890"
	if err := m.SetPoolProxy(pool); err != nil {
		t.Fatal(err)
	}
	if m.GlobalProxy() != "http://saved.example:8080" || m.ProxyAddr() != pool {
		t.Fatal("pool changed the saved proxy or did not become the effective egress")
	}
	s := &Server{m: m}
	tr := s.httpProxyTransport(httpExec{UseRecordingProxy: true})
	if tr == nil {
		t.Fatal("custom HTTP recording fallback bypassed the managed proxy")
	}
	u, err := tr.Proxy(nil)
	if err != nil || u == nil || u.String() != pool {
		t.Fatal("custom HTTP tool did not inherit managed egress")
	}
	tr.CloseIdleConnections()
	if err := m.SetPoolProxy("file:///tmp/not-a-proxy"); err == nil {
		t.Fatal("invalid overlay accepted")
	}
	if m.ProxyAddr() != pool {
		t.Fatal("invalid overlay destroyed the current working proxy")
	}
	if err := m.SetPoolProxy(""); err != nil {
		t.Fatal(err)
	}
	if m.ProxyAddr() != m.GlobalProxy() {
		t.Fatal("disabling the pool did not restore the saved proxy")
	}
}

func TestManagedProxyOverlayDoesNotExposeCredentialsAsHost(t *testing.T) {
	m := &Manager{}
	if err := m.SetPoolProxy("http://pool-user:secret@127.0.0.1:17890"); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(proxyWithoutCredentials(m.ProxyAddr()))
	if err != nil || u.User != nil || u.Host != "127.0.0.1:17890" {
		t.Fatal("proxy display retained credentials")
	}
}
