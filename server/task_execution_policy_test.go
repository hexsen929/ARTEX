package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/egress"
	"github.com/hexsen929/openai/intercept"
	"github.com/hexsen929/openai/traffic"
)

func TestEffectiveActionLevelFollowsGlobalNoiseProfile(t *testing.T) {
	previous := egress.CurrentProfile()
	t.Cleanup(func() { egress.SetProfile(previous) })
	for _, tc := range []struct {
		profile string
		level   int
	}{{"off", 1}, {"quiet", 1}, {"balanced", 2}, {"aggressive", 3}} {
		profile, ok := egress.ProfileByName(tc.profile)
		if !ok {
			t.Fatalf("unknown fixture profile %s", tc.profile)
		}
		egress.SetProfile(profile)
		if got := effectiveActionLevel(0); got != tc.level {
			t.Errorf("global profile %s gives action level %d, want %d", tc.profile, got, tc.level)
		}
	}
}

func TestTaskRiskRequiresApprovalForMutatingRequestAndBlocksRequiredDirectRoute(t *testing.T) {
	skipWithoutDSN(t)
	manager, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	task, err := manager.CreateTaskWithOptions("risk approval fixture", "POST should require a higher level", db.TaskCreateOptions{ExtNoiseLevel: 1})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.pg.DeleteTask(taskID) }()
	policy := manager.taskActionPolicy(task)
	manager.mu.Lock()
	manager.globalProxy = ""
	manager.poolProxy = ""
	manager.mu.Unlock()
	manager.taskProxy = newTaskProxyManager(t.TempDir(), emptyTaskTunnelLister{}, manager.EffectiveProxy, func() *traffic.Traffic { return nil })
	defer manager.closeTaskProxies()
	if err := policy(t.Context(), "http_request", nil, "https://policy-target.example.test/read", "GET"); err != nil {
		t.Fatalf("read-only L1 action was blocked: %v", err)
	}
	base := intercept.WithTaskContext(context.Background(), task.ID, "worker", nil)
	ctx := intercept.WithTargetScope(base, task.targetScope(0))
	completed := make(chan error, 1)
	go func() {
		completed <- policy(ctx, "http_request", []byte(`{"url":"https://policy-target.example.test/update","method":"POST"}`), "https://policy-target.example.test/update", "POST")
	}()
	var pendingID int64
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := manager.pg.QueryRow(`SELECT id FROM intercept_pending WHERE task_id=$1 AND tool_name='http_request' AND status='pending' ORDER BY id DESC LIMIT 1`, task.ID).Scan(&pendingID); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pendingID == 0 {
		t.Fatal("higher-noise action did not enter the platform approval queue")
	}
	if err := manager.interceptor.Decide(pendingID, false, "fixture-operator", "127.0.0.1"); err != nil {
		t.Fatalf("deny decision could not settle waiter: %v", err)
	}
	if err := <-completed; err == nil {
		t.Fatal("mutating request continued after denial")
	}
	if _, err := manager.pg.SetTaskExposureMode(t.Context(), taskID, "require_proxy"); err != nil {
		t.Fatal(err)
	}
	if err := policy(t.Context(), "WebFetch", nil, "https://policy-target.example.test/read", "GET"); err == nil {
		t.Fatal("task with required-proxy policy was allowed to use direct egress")
	}
	if addr, ca, err := manager.TaskProxyForTaskChecked(t.Context(), taskID); err == nil {
		p, _ := manager.pg.TaskExecutionPolicy(t.Context(), taskID)
		t.Fatalf("required-proxy task route resolver returned a direct route addr=%q ca=%q policy=%+v route=%+v", addr, ca, p, manager.TaskProxyRouteStatus(t.Context(), taskID))
	}
	if route := manager.TaskProxyRouteStatus(t.Context(), taskID); route.Mode != "blocked" || route.ExposureMode != "require_proxy" {
		t.Fatalf("required-proxy route status=%+v", route)
	}
	if _, err := manager.pg.SetTaskExposureMode(t.Context(), taskID, "inherit"); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetPoolProxy("http://127.0.0.1:18080"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.SetPoolProxy("") }()
	if route := manager.TaskProxyRouteStatus(t.Context(), taskID); route.Mode != "global" {
		t.Fatalf("inherited policy ignored the active global proxy-pool overlay: %+v", route)
	}
	if addr, _, err := manager.TaskProxyForTaskChecked(t.Context(), taskID); err != nil || addr == "" {
		t.Fatalf("inherited policy did not resolve through the active proxy-pool overlay: addr=%q err=%v", addr, err)
	}
	if _, err := manager.pg.SetTaskExposureMode(t.Context(), taskID, "direct"); err != nil {
		t.Fatal(err)
	}
	if addr, ca, err := manager.TaskProxyForTaskChecked(t.Context(), taskID); err != nil || addr != "" || ca != "" {
		t.Fatalf("explicit direct mode should route direct with empty proxy: addr=%q ca=%q err=%v", addr, ca, err)
	}
	if route := manager.TaskProxyRouteStatus(t.Context(), taskID); route.Mode != "direct" || route.ExposureMode != "direct" {
		t.Fatalf("direct route status=%+v", route)
	}
	ctx = agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: taskID})
	transport := (&Server{m: manager}).httpToolTransport(ctx, "http-tool", httpExec{URL: "http://policy-target.example.test/"})
	if transport == nil || transport.Proxy != nil || transport.DialContext == nil {
		t.Fatalf("explicit direct policy produced no protected direct HTTP transport: %+v", transport)
	}
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ip":"198.51.100.44"}`)
	}))
	defer echo.Close()
	report := (&Server{m: manager}).measureTaskEgress(t.Context(), taskID, echo.URL, false)
	if report.Route.Mode != "direct" || report.Task == nil || !report.Task.OK || report.Task.IP != "198.51.100.44" {
		t.Fatalf("explicit direct policy egress test did not probe direct: %+v", report)
	}
}

func TestTaskExecutionPolicyHTTPReadAndUpdate(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	task, err := m.CreateTask("execution policy API", "policy GET and update", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() { _ = m.pg.DeleteTask(taskID) }()
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	defer stopTestServer(t, s, cancel)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/tasks/"+task.ID+"/execution-policy", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodPut, "/api/tasks/"+task.ID+"/execution-policy", strings.NewReader(`{"exposure_mode":"require_proxy"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
	policy, err := m.pg.TaskExecutionPolicy(t.Context(), taskID)
	if err != nil || policy.ExposureMode != "require_proxy" {
		t.Fatalf("policy=%+v err=%v", policy, err)
	}
}
