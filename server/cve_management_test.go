package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hexsen929/openai/cvecorpus"
)

func TestCVEFilteredBrowseUsesOfflineSnapshot(t *testing.T) {
	s := offlineFixture(t)
	rec := httptest.NewRecorder()
	s.cveSearchUI(rec, httptest.NewRequest(http.MethodGet, "/api/cve/search?vendor=fixture&product=product&year=2026&limit=1", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "CVE-2026-12345") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.cveSearchUI(rec, httptest.NewRequest(http.MethodGet, "/api/cve/search?offset=-1", nil))
	if rec.Code != 400 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.cveStatus(rec, httptest.NewRequest(http.MethodGet, "/api/cve/status", nil))
	var out map[string]any
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil || out["source"] != "offline" || out["total"] != float64(1) {
		t.Fatal(rec.Body.String())
	}
}
func TestCVEManagedPathRejectsSymlink(t *testing.T) {
	s := &Server{dataDir: t.TempDir()}
	if err := os.Symlink(t.TempDir(), filepath.Join(s.dataDir, "resources")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.managedCVEPath(); err == nil {
		t.Fatal("symlink accepted")
	}
}
func TestCVEOnlyOneSyncRunsAndCancellationUsesServerLifetime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{ctx: ctx, dataDir: t.TempDir()}
	entered := make(chan struct{})
	done := make(chan struct{})
	var once sync.Once
	s.cveManagement = &cveManagement{wake: make(chan struct{}, 1), sync: func(ctx context.Context, path string, o cvecorpus.SyncOptions) (cvecorpus.SyncResult, error) {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		close(done)
		return cvecorpus.SyncResult{Written: 1}, ctx.Err()
	}}
	if err := s.startCVESync(2); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("sync not started")
	}
	if err := s.startCVESync(2); err == nil {
		t.Fatal("concurrent sync admitted")
	}
	rec := httptest.NewRecorder()
	s.cveSyncStop(rec, httptest.NewRequest(http.MethodPost, "/api/cve/sync/stop", nil))
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sync not cancelled")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.cveManagement.mu.Lock()
		running := s.cveManagement.running
		stopped := s.cveManagement.stopped
		s.cveManagement.mu.Unlock()
		if !running {
			if !stopped {
				t.Fatal("stop state was lost")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("sync did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}
func TestCVEManagementStartupIsReadOnlyAndDefaultOffline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{ctx: ctx, dataDir: t.TempDir()}
	t.Setenv("NVD_API_KEY", "synthetic-cve-key")
	t.Setenv("OPENAI_CVE_AUTOSYNC", "")
	s.initCVEManagement()
	if s.cveManagement.apiKey != "synthetic-cve-key" || s.cveManagement.auto {
		t.Fatal("credential capture/default failed")
	}
	entries, err := os.ReadDir(s.dataDir)
	if err != nil || len(entries) != 0 {
		t.Fatal("startup created data", entries, err)
	}
}
