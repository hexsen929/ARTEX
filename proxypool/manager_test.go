package proxypool

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestProxyPoolCoreHelper is an isolated synthetic engine launched only by the
// lifecycle tests below. It has no target workload or external network access.
func TestProxyPoolCoreHelper(t *testing.T) {
	var path string
	for i, arg := range os.Args {
		if arg == "-f" && i+1 < len(os.Args) {
			path = os.Args[i+1]
		}
	}
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		os.Exit(2)
	}
	var config map[string]any
	if json.Unmarshal(data, &config) != nil {
		os.Exit(2)
	}
	secret := config["secret"].(string)
	auth := config["authentication"].([]any)[0].(string)
	mu := sync.Mutex{}
	selected := "REJECT"
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "denied", 401)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "synthetic", "environment_clean": os.Getenv("OPENAI_PROXY_POOL_SENTINEL") == ""})
		case r.URL.Path == "/selection":
			_ = json.NewEncoder(w).Encode(map[string]string{"name": selected})
		case r.URL.Path == "/configs" && r.Method == http.MethodPut:
			var body struct {
				Payload string `json:"payload"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || json.Unmarshal([]byte(body.Payload), &config) != nil {
				http.Error(w, "invalid", 400)
				return
			}
			selected = "REJECT"
			w.WriteHeader(204)
		case r.URL.Path == "/proxies/OpenAI-POOL" && r.Method == http.MethodPut:
			var body struct {
				Name string `json:"name"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				http.Error(w, "invalid", 400)
				return
			}
			selected = body.Name
			w.WriteHeader(204)
		case strings.HasSuffix(r.URL.Path, "/delay"):
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/proxies/"), "/delay")
			for _, raw := range config["proxies"].([]any) {
				n := raw.(map[string]any)
				if n["name"] != name {
					continue
				}
				if n["server"] == "down.example" {
					http.Error(w, "unavailable", 503)
					return
				}
				if n["server"] == "slow.example" {
					<-r.Context().Done()
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]int{"delay": 12})
				return
			}
			http.Error(w, "missing", 404)
		default:
			http.NotFound(w, r)
		}
	})
	mixed, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(int(config["mixed-port"].(float64))))
	if err != nil {
		os.Exit(2)
	}
	go func() {
		_ = http.Serve(mixed, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(auth)) {
				w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
				http.Error(w, "proxy authentication required", 407)
				return
			}
			mu.Lock()
			reject := selected == "REJECT"
			mu.Unlock()
			if reject {
				http.Error(w, "pool exhausted", 503)
				return
			}
			_, _ = w.Write([]byte("synthetic proxy request"))
		}))
	}()
	_ = http.ListenAndServe(config["external-controller"].(string), handler)
	os.Exit(0)
}

func syntheticCore(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell launcher is a Unix-only fixture; production process launcher remains cross-platform")
	}
	path := filepath.Join(t.TempDir(), "mihomo-fixture")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(binary, "'", "'\\''") + "' -test.run='^TestProxyPoolCoreHelper$' -- \"$@\"\n"
	if err = os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func syntheticConfig(t *testing.T) Config {
	t.Helper()
	c := DefaultConfig()
	c.Enabled = true
	c.Auto = true
	c.MihomoPath = syntheticCore(t)
	c.Nodes = []Node{{ID: "first", Name: "first", Type: "http", Server: "healthy.example", Port: 3128, Username: "synthetic-user", Password: "synthetic-password"}, {ID: "second", Name: "second", Type: "socks5", Server: "healthy-two.example", Port: 1080}}
	return c
}

func TestManagedPoolLifecyclePinRotateAndRollback(t *testing.T) {
	t.Setenv("OPENAI_PROXY_POOL_SENTINEL", "synthetic-parent-secret")
	var endpoint string
	var endpointMu sync.Mutex
	failSave := false
	m, err := New(context.Background(), t.TempDir(), func(raw string) error { endpointMu.Lock(); endpoint = raw; endpointMu.Unlock(); return nil }, func(context.Context, Config) error {
		if failSave {
			return errors.New("fixture storage failure")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c := syntheticConfig(t)
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	firstProcess := m.process
	firstEndpoint := firstProcess.endpoint
	if s := m.Snapshot(); !s.Enabled || s.State != "ready" || s.CurrentID != "first" {
		t.Fatalf("running state: %+v", s)
	}
	var version struct {
		Clean bool `json:"environment_clean"`
	}
	if err = firstProcess.request(context.Background(), http.MethodGet, "/version", nil, &version); err != nil || !version.Clean {
		t.Fatal("mihomo inherited the service environment")
	}
	st, err := os.Stat(filepath.Join(firstProcess.dir, "config.json"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("runtime configuration is not private")
	}
	if err = m.Control(context.Background(), "pin", "second"); err != nil {
		t.Fatal(err)
	}
	if s := m.Snapshot(); s.PinnedID != "second" || s.CurrentID != "second" {
		t.Fatalf("pin state: %+v", s)
	}
	if err = m.Control(context.Background(), "rotate", ""); err == nil {
		t.Fatal("rotated a pinned node")
	}
	if err = m.Control(context.Background(), "unpin", ""); err != nil {
		t.Fatal(err)
	}
	if err = m.Control(context.Background(), "rotate", ""); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().CurrentID != "first" {
		t.Fatal("rotation failed")
	}
	invalid := c
	invalid.MihomoPath = filepath.Join(t.TempDir(), "missing")
	if err = m.Configure(context.Background(), invalid); err == nil || m.process != firstProcess || !firstProcess.alive() {
		t.Fatal("invalid edit displaced the working process")
	}
	failSave = true
	if err = m.Configure(context.Background(), c); err == nil || m.process != firstProcess || !firstProcess.alive() {
		t.Fatal("storage failure displaced the working process")
	}
	failSave = false
	endpointMu.Lock()
	currentEndpoint := endpoint
	endpointMu.Unlock()
	if currentEndpoint != firstEndpoint {
		t.Fatal("failed config did not restore the previous egress")
	}
	u, _ := url.Parse(firstEndpoint)
	transport := &http.Transport{Proxy: http.ProxyURL(u)}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second}
	resp, err := client.Get("http://fixture.invalid/request")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("authenticated mixed-port request failed")
	}
	c.Enabled = false
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Enabled || firstProcess.alive() {
		t.Fatal("disabled pool left a core running")
	}
	endpointMu.Lock()
	currentEndpoint = endpoint
	endpointMu.Unlock()
	if currentEndpoint != "" {
		t.Fatal("disable did not restore the original egress callback")
	}
}

func TestAsyncNodeChecksPublishResultsIncrementallyAndEnableFromFreshHealth(t *testing.T) {
	fastFinished := make(chan struct{}, 2)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Proxy-Authorization")
		if auth == "Basic "+base64.StdEncoding.EncodeToString([]byte("slow:secret")) {
			<-r.Context().Done()
			return
		}
		select {
		case fastFinished <- struct{}{}:
		default:
		}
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

	var endpoint string
	m, err := New(context.Background(), t.TempDir(), func(raw string) error { endpoint = raw; return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c := DefaultConfig()
	c.HealthURL = "http://health.fixture.invalid/probe"
	c.HealthTimeoutMS = 1200
	c.Nodes = []Node{
		{ID: "fast", Name: "fast", Type: "http", Server: "127.0.0.1", Port: port, Username: "fast", Password: "secret"},
		{ID: "slow", Name: "slow", Type: "http", Server: "127.0.0.1", Port: port, Username: "slow", Password: "secret"},
	}
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err = m.StartChecks(nil); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatal("asynchronous test-all waited for the node requests")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snapshot := m.Snapshot()
		byID := map[string]Health{}
		for _, h := range snapshot.Health {
			byID[h.ID] = h
		}
		if byID["fast"].Healthy && byID["slow"].Checking {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	snapshot := m.Snapshot()
	byID := map[string]Health{}
	for _, h := range snapshot.Health {
		byID[h.ID] = h
	}
	if !byID["fast"].Healthy || !byID["slow"].Checking {
		t.Fatalf("fast result was not visible while slow node was still checking: %+v", byID)
	}
	select {
	case <-fastFinished:
	default:
		t.Fatal("fast proxy was not probed")
	}

	enabled := c
	enabled.Enabled = true
	started = time.Now()
	if err = m.Configure(context.Background(), enabled); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatal("enabling waited for another slow node after one node had passed")
	}
	if snapshot = m.Snapshot(); snapshot.CurrentID != "fast" || !snapshot.Enabled || endpoint == "" {
		t.Fatalf("the node that passed its test was not immediately selected: %+v endpoint=%q", snapshot, endpoint)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.RLock()
		probesActive := len(m.probeActive) > 0
		m.mu.RUnlock()
		if !probesActive {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	controlCheckDone := make(chan error, 1)
	go func() { controlCheckDone <- m.Control(context.Background(), "check", "") }()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.RLock()
		checking := m.checkCancel != nil
		m.mu.RUnlock()
		if checking {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	m.mu.RLock()
	checking := m.checkCancel != nil
	m.mu.RUnlock()
	if !checking {
		select {
		case checkErr := <-controlCheckDone:
			t.Fatalf("the synchronous health check ended before cancellation: %v; status=%+v", checkErr, m.Snapshot())
		default:
			t.Fatalf("the synchronous health check did not start; status=%+v", m.Snapshot())
		}
	}
	started = time.Now()
	if err = m.StartChecks([]string{"fast"}); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) > 500*time.Millisecond {
		t.Fatal("starting one node test waited for the synchronous whole-pool check")
	}
	select {
	case err = <-controlCheckDone:
		if err == nil {
			t.Fatal("the superseded whole-pool check unexpectedly completed normally")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("starting a node test did not cancel the blocking whole-pool check")
	}
}

func TestLivePoolReconfigurationDoesNotWaitForStaleHealthChecks(t *testing.T) {
	m, err := New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c := syntheticConfig(t)
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	for id, health := range m.health {
		health.CheckedAt = time.Now().Add(-time.Hour)
		m.health[id] = health
	}
	m.mu.Unlock()

	updated := c
	updated.Nodes = append([]Node{}, c.Nodes[1:]...)
	started := time.Now()
	if err = m.Configure(context.Background(), updated); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("removing a node waited for stale health checks: %s", elapsed)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snapshot := m.Snapshot()
		if snapshot.CurrentID == "second" && snapshot.State == "ready" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("remaining node did not become usable after its background check: %+v", m.Snapshot())
}

func TestPoolRestorationFailureAndExhaustionBlockDirectEgress(t *testing.T) {
	var endpoint string
	m, err := New(context.Background(), t.TempDir(), func(raw string) error { endpoint = raw; return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	c := DefaultConfig()
	c.Enabled = true
	c.MihomoPath = "/missing/fixture-mihomo"
	c.Nodes = []Node{{ID: "down", Type: "http", Server: "down.example", Port: 3128}}
	if err = m.Restore(context.Background(), c); err == nil {
		t.Fatal("missing engine was reported as working")
	}
	if endpoint == "" || endpoint != m.denyEndpoint || m.Snapshot().State != "unavailable" {
		t.Fatal("startup failure did not install the rejecting proxy")
	}
	u, _ := url.Parse(endpoint)
	tr := &http.Transport{Proxy: http.ProxyURL(u)}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: time.Second}
	resp, err := client.Get("http://fixture.invalid/blocked")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatal("startup barrier did not reject traffic")
	}
	c.MihomoPath = syntheticCore(t)
	if err = m.Configure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().State != "exhausted" {
		t.Fatal("exhausted pool reported ready")
	}
	var selection struct {
		Name string `json:"name"`
	}
	if err = m.process.request(context.Background(), http.MethodGet, "/selection", nil, &selection); err != nil || selection.Name != "REJECT" {
		t.Fatal("exhaustion did not select REJECT")
	}
	if err = m.Control(context.Background(), "check", ""); !errors.Is(err, ErrExhausted) {
		t.Fatalf("exhaustion result: %v", err)
	}
}

func TestPoolCloseCancelsInFlightHealthAndWaitsForChild(t *testing.T) {
	m, err := New(context.Background(), t.TempDir(), func(string) error { return nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := syntheticConfig(t)
	c.Nodes[0].Server = "slow.example"
	finished := make(chan error, 1)
	go func() { finished <- m.Configure(context.Background(), c) }()
	time.Sleep(150 * time.Millisecond)
	started := time.Now()
	m.Close()
	if elapsed := time.Since(started); elapsed > 4*time.Second {
		t.Fatalf("shutdown waited %s for a health request", elapsed)
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("configuration did not stop during shutdown")
	}
	select {
	case <-m.Done():
	default:
		t.Fatal("pool shutdown was not joined")
	}
	if m.Snapshot().Enabled {
		t.Fatal(fmt.Sprint("child still running after manager shutdown"))
	}
}
