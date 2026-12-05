package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hexsen929/openai/proxypool"
)

func TestProxyPoolNodeEditingPreservesLegacyCredentialsAndDisabledPool(t *testing.T) {
	pool, err := proxypool.New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	c := proxypool.DefaultConfig()
	c.LegacyImported = true
	c.Nodes = []proxypool.Node{{ID: "old-node", Name: "legacy", Type: "socks5", Server: "node.example", Port: 1080, Username: "synthetic-user", Password: "synthetic-password", Disabled: true}}
	if err = pool.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	s := &Server{proxyPool: pool}
	mux := http.NewServeMux()
	s.registerProxyPoolRoutes(mux)
	request := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := request("/api/proxy-pool/nodes/old-node", `{"disabled":false,"name":"restored node"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("node edit failed: %d %s", w.Code, w.Body)
	}
	updated := pool.Config()
	if updated.Enabled || !updated.LegacyImported || updated.Nodes[0].Disabled || updated.Nodes[0].Username != "synthetic-user" || updated.Nodes[0].Password != "synthetic-password" {
		t.Fatal("editing an imported node changed pool enablement, marker, or credentials")
	}
	if strings.Contains(w.Body.String(), "synthetic-user") || strings.Contains(w.Body.String(), "synthetic-password") {
		t.Fatal("node edit response exposed write-only credentials")
	}
	var view struct {
		Status struct {
			Backend string `json:"backend"`
		} `json:"status"`
		Config struct {
			LegacyImported  bool `json:"legacy_imported"`
			NativeSupported bool `json:"native_supported"`
		} `json:"config"`
	}
	if json.Unmarshal(w.Body.Bytes(), &view) != nil || view.Status.Backend != "native" || !view.Config.LegacyImported || !view.Config.NativeSupported {
		t.Fatal("restored ordinary proxy pool is missing its native compatibility status")
	}
	if w = request("/api/proxy-pool/nodes/missing", `{"disabled":false}`); w.Code != http.StatusNotFound {
		t.Fatal("missing node was silently created")
	}
	if w = request("/api/proxy-pool/nodes/old-node", `{"disabled":true,"url":"http://other.example:3128"}`); w.Code != http.StatusBadRequest || pool.Config().Nodes[0].Disabled {
		t.Fatal("unknown edit fields were accepted or partially applied")
	}
}
