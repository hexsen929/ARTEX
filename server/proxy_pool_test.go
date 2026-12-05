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

func TestProxyPoolHTTPKeepsCredentialsPrivateAndDoesNotEnableOnImport(t *testing.T) {
	pool, err := proxypool.New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &Server{proxyPool: pool}
	mux := http.NewServeMux()
	s.registerProxyPoolRoutes(mux)
	request := func(method, path string, body any) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(data)))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	uri := "http://synthetic-user:synthetic-password" + "@" + "node.example:3128#synthetic-node"
	w := request(http.MethodPost, "/api/proxy-pool/import", map[string]any{"content": uri})
	if w.Code != 200 {
		t.Fatalf("import failed: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "synthetic-password") || strings.Contains(w.Body.String(), "synthetic-user") {
		t.Fatal("import response exposed credentials")
	}
	if pool.Config().Enabled || len(pool.Config().Nodes) != 1 {
		t.Fatal("import changed enablement or lost the node")
	}
	w = request(http.MethodPut, "/api/proxy-pool/config", map[string]any{"enabled": true, "mihomo_path": "/missing/synthetic-core"})
	if w.Code != 400 || pool.Config().Enabled {
		t.Fatal("missing core was reported as enabled")
	}
	w = request(http.MethodPut, "/api/proxy-pool/config", map[string]any{"enabled": false, "unknown_setting": true})
	if w.Code != 400 {
		t.Fatal("unknown settings were silently accepted")
	}
	w = request(http.MethodPost, "/api/proxy-pool/control", map[string]any{"action": "rotate"})
	if w.Code != 400 {
		t.Fatal("disabled proxy pool accepted rotate")
	}
	nodeID := pool.Config().Nodes[0].ID
	w = request(http.MethodDelete, "/api/proxy-pool/nodes/"+nodeID, nil)
	if w.Code != 200 || len(pool.Config().Nodes) != 0 {
		t.Fatal("node deletion did not persist")
	}
}

func TestProxyPoolHTTPDoesNotExposeSubscriptionOrGrantAgentBindings(t *testing.T) {
	pool, err := proxypool.New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	c := proxypool.DefaultConfig()
	c.Subscriptions = []proxypool.Subscription{{Name: "fixture", URL: "https://subscription.example/list?token=synthetic-private-token"}}
	if err = pool.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(proxyPoolResponse(pool))
	if strings.Contains(string(b), "synthetic-private-token") || strings.Contains(string(b), "subscription.example") {
		t.Fatal("subscription URL was returned by status")
	}
	s := &Server{proxyPool: pool}
	tools := s.proxyPoolTools()
	if len(tools) != 1 || tools[0].Name() != "proxy_pool_control" {
		t.Fatal("proxy pool host tool is missing")
	}
	schema, _ := json.Marshal(tools[0].InputSchema())
	if !strings.Contains(string(schema), `"action"`) || !strings.Contains(string(schema), `"pin"`) {
		t.Fatal("host tool schema does not expose pool controls")
	}
}

func TestProxySubscriptionFetchRejectsInsecureURLsBeforeNetwork(t *testing.T) {
	for _, raw := range []string{"http://subscription.example/list", "file:///private/config", "https://user" + "@" + "subscription.example/list", "https://subscription.example/list#fragment"} {
		if _, err := fetchProxySubscription(context.Background(), raw); err == nil {
			t.Fatal("insecure subscription URL was accepted")
		}
	}
}
