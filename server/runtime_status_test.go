package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuntimeResourceCountersAndWindow(t *testing.T) {
	sampler := &runtimeSampler{started: time.Now()}
	now := time.Now()
	for i := 0; i < 20; i++ {
		sampler.record(now.Add(time.Duration(i-19)*5*time.Second), hostResourceCounters{
			cpuCounters: true, cpuTotal: uint64(100 + i*100), cpuIdle: uint64(20 + i*75),
			memoryUsed: 300, memoryTotal: 1000, diskUsed: 400, diskTotal: 1000,
		})
	}
	data := sampler.snapshot(now)
	history := data["history"].([]resourcePoint)
	if len(history) != 13 || history[0].At.Before(now.Add(-time.Minute)) {
		t.Fatalf("history must retain only the last minute with a fixed count bound: %+v", history)
	}
	last := data["current"].(resourcePoint)
	if last.CPUPercent == nil || *last.CPUPercent != 25 || last.MemoryPercent == nil || *last.MemoryPercent != 30 || last.DiskPercent == nil || *last.DiskPercent != 40 {
		t.Fatalf("incorrect host utilization: %+v", last)
	}
	if status := sampler.snapshot(now.Add(16 * time.Second))["status"]; status != "stale" {
		t.Fatalf("stale data must be marked, got %v", status)
	}
	if rows := sampler.snapshot(now.Add(61 * time.Second))["history"].([]resourcePoint); len(rows) != 0 {
		t.Fatalf("expired history must not survive a stopped sampler: %+v", rows)
	}
}

func TestRuntimeResourceUnavailableAndCounterReset(t *testing.T) {
	sampler := &runtimeSampler{}
	now := time.Now()
	sampler.record(now, hostResourceCounters{cpuCounters: true, cpuTotal: 1000, cpuIdle: 500})
	sampler.record(now.Add(time.Second), hostResourceCounters{cpuCounters: true, cpuTotal: 100, cpuIdle: 50})
	last := sampler.snapshot(now.Add(time.Second))["current"].(resourcePoint)
	if last.CPUPercent != nil || last.MemoryPercent != nil || last.DiskPercent != nil || len(last.Unavailable) != 3 {
		t.Fatalf("missing counters are unknown rather than zero: %+v", last)
	}
	invalid := math.NaN()
	if resourcePercent(&invalid) != nil || resourceRatio(50, 0) != nil {
		t.Fatal("invalid values must not be serialized as numeric measurements")
	}
	if data, err := json.Marshal(sampler.snapshot(now.Add(time.Second))); err != nil || !strings.Contains(string(data), `"cpu_percent":null`) {
		t.Fatalf("null measurement encoding: %s, %v", data, err)
	}
}

func TestRuntimeSamplerStopsWithServerContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var reads atomic.Int32
	started := make(chan struct{}, 1)
	sampler := newRuntimeSamplerWithReader(ctx, "private-path", time.Hour, func(ctx context.Context, path string) hostResourceCounters {
		reads.Add(1)
		if path != "private-path" {
			t.Errorf("wrong sampler disk path: %q", path)
		}
		started <- struct{}{}
		<-ctx.Done()
		return hostResourceCounters{}
	})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("sampler did not start")
	}
	cancel()
	select {
	case <-sampler.done:
	case <-time.After(time.Second):
		t.Fatal("sampler leaked after server shutdown")
	}
	if reads.Load() != 1 {
		t.Fatal("sampler kept collecting after cancellation")
	}
}

func TestSidebarStatusUsesLifecycleWithoutTaskContent(t *testing.T) {
	s := &Server{m: &Manager{tasks: map[string]*Task{
		"1": {ID: "1", Description: "private task content", Queued: true},
		"2": {ID: "2", Paused: true},
		"3": {ID: "3", Status: "done"},
	}}}
	rec := httptest.NewRecorder()
	s.sidebarStatus(rec, httptest.NewRequest("GET", "/api/sidebar-status", nil))
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("response %d %v", rec.Code, rec.Header())
	}
	var result struct {
		Tasks map[string]int `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Tasks["total"] != 3 || result.Tasks["queued"] != 1 || result.Tasks["paused"] != 1 || result.Tasks["terminal"] != 1 {
		t.Fatalf("incorrect lifecycle totals: %+v", result.Tasks)
	}
	if strings.Contains(rec.Body.String(), "private") || strings.Contains(rec.Body.String(), "Description") {
		t.Fatal("sidebar leaked task content")
	}
}

func TestRuntimeStatusRoutesRequireAuthentication(t *testing.T) {
	s := &Server{jwtKey: []byte("synthetic-resource-status-test-key-32")}
	handler := s.Handler()
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/sidebar-status", "/api/system/resources"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s returned %d", path, response.Code)
		}
		request = httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("authenticated %s returned %d: %s", path, response.Code, response.Body.String())
		}
	}
}

func TestRuntimeCommandsDoNotInheritApplicationSecrets(t *testing.T) {
	t.Setenv("OPENAI_RESOURCE_TEST_SECRET", "synthetic-never-forward-to-telemetry")
	t.Setenv("OPENAI_PG_DSN", "synthetic-private-database")
	command := resourceCommand(context.Background(), "not-executed-in-this-test", "fixed-argument")
	for _, entry := range command.Env {
		if strings.HasPrefix(entry, "OPENAI_") || strings.Contains(entry, "synthetic-") {
			t.Fatalf("telemetry command inherited an application credential: %s", strings.SplitN(entry, "=", 2)[0])
		}
	}
}
