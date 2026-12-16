package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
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

func TestProxyPoolNodeCredentialActionsAndBulkDelete(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(proxyURL.Port())
	if err != nil {
		t.Fatal(err)
	}
	pool, err := proxypool.New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	c := proxypool.DefaultConfig()
	c.HealthURL = "http://health.fixture.invalid/probe"
	c.HealthTimeoutMS = 1000
	c.PinnedID = "node_a"
	c.Nodes = []proxypool.Node{
		{ID: "node_a", Name: "one", Type: "http", Server: "127.0.0.1", Port: port, Username: "fixture-user", Password: "fixture-password"},
		{ID: "node_b", Name: "two", Type: "http", Server: "127.0.0.1", Port: port, UUID: "12345678-1234-1234-1234-123456789abc", Cipher: "fixture-cipher"},
	}
	if err = pool.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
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

	status := request(http.MethodGet, "/api/proxy-pool", nil)
	if status.Code != http.StatusOK || strings.Contains(status.Body.String(), "fixture-password") || strings.Contains(status.Body.String(), "fixture-user") {
		t.Fatal("ordinary pool status exposed node credentials")
	}
	credentials := request(http.MethodGet, "/api/proxy-pool/nodes/node_a/credentials", nil)
	if credentials.Code != http.StatusOK || credentials.Header().Get("Cache-Control") != "no-store" || !strings.Contains(credentials.Body.String(), "fixture-password") || !strings.Contains(credentials.Body.String(), "fixture-user") {
		t.Fatalf("explicit credential reveal failed: %d %s", credentials.Code, credentials.Body)
	}
	updated := request(http.MethodPut, "/api/proxy-pool/nodes/node_a", map[string]string{"username": "updated-user", "password": "updated-password"})
	if updated.Code != http.StatusOK || strings.Contains(updated.Body.String(), "updated-password") {
		t.Fatalf("credential update failed or leaked its response: %d %s", updated.Code, updated.Body)
	}
	credentials = request(http.MethodGet, "/api/proxy-pool/nodes/node_a/credentials", nil)
	if credentials.Code != http.StatusOK || !strings.Contains(credentials.Body.String(), "updated-password") || !strings.Contains(credentials.Body.String(), "updated-user") {
		t.Fatalf("updated credentials were not saved: %d %s", credentials.Code, credentials.Body)
	}
	enabled := pool.Config()
	enabled.Enabled = true
	if err = pool.Configure(context.Background(), enabled); err != nil {
		t.Fatalf("enable test pool: %v", err)
	}

	check := request(http.MethodPost, "/api/proxy-pool/nodes/node_a/check", map[string]any{})
	if check.Code != http.StatusAccepted {
		t.Fatalf("single-node test did not start asynchronously: %d %s", check.Code, check.Body)
	}
	deleted := request(http.MethodDelete, "/api/proxy-pool/nodes", map[string][]string{"ids": {"node_a", "node_b"}})
	if deleted.Code != http.StatusOK || len(pool.Config().Nodes) != 0 || pool.Config().PinnedID != "" || pool.Config().Enabled {
		t.Fatalf("bulk delete did not complete and clear the pin: %d %+v", deleted.Code, pool.Config())
	}
}

func TestProxySubscriptionFetchRejectsInsecureURLsBeforeNetwork(t *testing.T) {
	for _, raw := range []string{"http://subscription.example/list", "file:///private/config", "https://user" + "@" + "subscription.example/list", "https://subscription.example/list#fragment"} {
		if _, err := fetchProxySubscription(context.Background(), raw); err == nil {
			t.Fatal("insecure subscription URL was accepted")
		}
	}
}
