package traffic

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

// OpenProxy creates an independently routed task listener and CA. Its sink is
// the parent recorder, so traffic search, evidence, rules and archives continue
// to use the authoritative shared index/tree. Closing it never closes that DB.
func (t *Traffic) OpenProxy(runtimeDir, addr string) (*Traffic, error) {
	if t == nil {
		return nil, fmt.Errorf("shared traffic recorder unavailable")
	}
	if t.parent != nil {
		return t.parent.OpenProxy(runtimeDir, addr)
	}
	t.childrenMu.Lock()
	defer t.childrenMu.Unlock()
	if t.stopping() || t.db == nil || t.proxy == nil {
		return nil, fmt.Errorf("shared traffic recorder unavailable")
	}
	caDir := filepath.Join(runtimeDir, "_ca")
	if err := os.MkdirAll(caDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(runtimeDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(caDir, 0o700); err != nil {
		return nil, err
	}
	child := &Traffic{dir: t.dir, addr: addr, db: t.db, fts: t.fts, parent: t, caDir: caDir, closed: make(chan struct{})}
	p, err := mproxy.NewProxy(&mproxy.Options{Addr: addr, SslInsecure: true, CaRootPath: caDir})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Join(caDir, "mitmproxy-ca.pem"), 0o600); err != nil {
		_ = p.Close()
		return nil, err
	}
	p.SetUpstreamProxy(func(*http.Request) (*url.URL, error) { return child.upstream.Load(), nil })
	p.SetShouldInterceptRule(func(r *http.Request) bool { return !t.tunneling(hostOnly(r.Host)) })
	p.AddAddon(&sink{t: t})
	child.proxy = p
	if t.children == nil {
		t.children = make(map[*Traffic]struct{})
	}
	t.children[child] = struct{}{}
	return child, nil
}
