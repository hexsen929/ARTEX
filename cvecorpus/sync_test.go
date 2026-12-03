package cvecorpus

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureCVE(id, description string) nvdCVE {
	c := nvdCVE{ID: id, Published: "2026-11-03T09:10:11.123", Descriptions: []nvdDescription{{Lang: "en", Value: description}}, References: []nvdReference{{URL: "https://fixture.invalid/advisory"}, {URL: "javascript:alert(1)"}}}
	var cfg struct {
		Nodes []nvdNode `json:"nodes"`
	}
	cfg.Nodes = []nvdNode{{Matches: []nvdMatch{{Criteria: `cpe:2.3:a:fixture_vendor:fixture_product:*:*:*:*:*:*:*:*`}}}}
	c.Configurations = append(c.Configurations, cfg)
	return c
}
func sendPage(t *testing.T, w http.ResponseWriter, index, total int, c nvdCVE) {
	t.Helper()
	page := nvdResponse{Start: index, Total: total, PerPage: 1}
	page.Vulnerabilities = append(page.Vulnerabilities, struct {
		CVE nvdCVE `json:"cve"`
	}{c})
	if err := json.NewEncoder(w).Encode(page); err != nil {
		t.Error(err)
	}
}
func newCorpus(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cve.db")
	if err := Prepare(context.Background(), path, ""); err != nil {
		t.Fatal(err)
	}
	return path
}
func configFor(server *httptest.Server) syncConfig {
	return syncConfig{endpoint: server.URL, client: server.Client(), now: func() time.Time { return time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) }}
}

func TestSyncPaginationPreservesSeedAndUpdatesSearchIndex(t *testing.T) {
	seed := newCorpus(t)
	d, err := open(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`INSERT INTO cve(id,year,vendor,products,published,desc,refs) VALUES('CVE-2026-1000',2026,'oldvendor','oldproduct','2026-01-01','obsolete-marker','[]')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	before, err := os.ReadFile(seed)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "managed", "cve.db")
	if err = Prepare(context.Background(), path, seed); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	requests := []time.Time{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, time.Now())
		mu.Unlock()
		if r.Header.Get("apiKey") != "synthetic-nvd-key" {
			t.Error("missing configured API key")
		}
		if got := r.URL.Query().Get("lastModStartDate"); got != "2026-11-26T10:00:00.000Z" {
			t.Errorf("window=%s", got)
		}
		index, _ := strconv.Atoi(r.URL.Query().Get("startIndex"))
		if index == 0 {
			sendPage(t, w, 0, 2, fixtureCVE("CVE-2026-1000", "updated-marker"))
		} else {
			sendPage(t, w, 1, 2, fixtureCVE("CVE-2026-1001", "newmarker"))
		}
	}))
	defer server.Close()
	cfg := configFor(server)
	cfg.delay = 15 * time.Millisecond
	result, err := syncWith(context.Background(), path, SyncOptions{Days: 7, APIKey: "synthetic-nvd-key"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if result.Fetched != 2 || result.Written != 2 || result.Pages != 2 {
		t.Fatalf("%+v", result)
	}
	mu.Lock()
	if len(requests) != 2 || requests[1].Sub(requests[0]) < 10*time.Millisecond {
		t.Errorf("pagination was not throttled: %v", requests)
	}
	mu.Unlock()
	rows, err := Search(context.Background(), path, Options{Query: "updated-marker", Vendor: "fixture_vendor", Product: "fixture_product", Year: 2026})
	if err != nil || len(rows) != 1 || rows[0].ID != "CVE-2026-1000" || rows[0].Published != "2026-11-03" || len(rows[0].Refs) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	rows, err = Search(context.Background(), path, Options{Query: "obsolete-marker"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("stale FTS content: %+v %v", rows, err)
	}
	rows, err = Search(context.Background(), path, Options{Vendor: "%"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("vendor filter is a wildcard: %+v %v", rows, err)
	}
	stats, err := Stats(context.Background(), path)
	if err != nil || stats.Total != 2 || stats.LastSuccess != "2026-12-03T10:00:00Z" {
		t.Fatalf("%+v %v", stats, err)
	}
	after, err := os.ReadFile(seed)
	if err != nil || sha256.Sum256(after) != sha256.Sum256(before) {
		t.Fatal("offline snapshot was modified", err)
	}
	readonly, err := open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer readonly.Close()
	if _, err = readonly.Exec("DELETE FROM cve"); err == nil {
		t.Fatal("query connection is writable")
	}
}

func TestPartialSyncDoesNotAdvanceCheckpointAndRetryIsIdempotent(t *testing.T) {
	path := newCorpus(t)
	var fail atomic.Bool
	fail.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index, _ := strconv.Atoi(r.URL.Query().Get("startIndex"))
		if index > 0 && fail.Load() {
			http.Error(w, "synthetic failure", http.StatusBadRequest)
			return
		}
		sendPage(t, w, index, 2, fixtureCVE(fmt.Sprintf("CVE-2026-%04d", 2000+index), "fixture marker"))
	}))
	defer server.Close()
	result, err := syncWith(context.Background(), path, SyncOptions{Days: 2}, configFor(server))
	if err == nil || result.Written != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	stats, err := Stats(context.Background(), path)
	if err != nil || stats.Total != 1 || stats.LastSuccess != "" {
		t.Fatalf("partial checkpoint: %+v %v", stats, err)
	}
	fail.Store(false)
	if _, err = syncWith(context.Background(), path, SyncOptions{Days: 2}, configFor(server)); err != nil {
		t.Fatal(err)
	}
	stats, err = Stats(context.Background(), path)
	if err != nil || stats.Total != 2 || stats.LastSuccess == "" {
		t.Fatalf("retry not idempotent: %+v %v", stats, err)
	}
}

func TestSyncCancellationInterruptsRequestAndRetainsCommittedPage(t *testing.T) {
	path := newCorpus(t)
	second := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("startIndex") == "0" {
			sendPage(t, w, 0, 2, fixtureCVE("CVE-2026-3000", "committed"))
			return
		}
		close(second)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := syncWith(ctx, path, SyncOptions{Days: 1}, configFor(server)); done <- err }()
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("second request did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled sync succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not stop request")
	}
	stats, err := Stats(context.Background(), path)
	if err != nil || stats.Total != 1 || stats.LastSuccess != "" {
		t.Fatalf("%+v %v", stats, err)
	}
}
func TestInvalidSeedDoesNotPublishManagedCorpus(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "bad.db")
	if err := os.WriteFile(seed, []byte("not sqlite"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "managed.db")
	if err := Prepare(context.Background(), path, seed); err == nil {
		t.Fatal("invalid seed accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid managed file published", err)
	}
}
func TestNVDNestedCPEAndEscapedFields(t *testing.T) {
	c := fixtureCVE("CVE-2026-4000", "description")
	c.Configurations[0].Nodes = []nvdNode{{Children: []nvdNode{{Matches: []nvdMatch{{Criteria: `cpe:2.3:a:fixture\:vendor:product\:name:*:*:*:*:*:*:*:*`}}}}}}
	e, ok := convertNVD(c)
	if !ok || e.Vendor != "fixture:vendor" || e.Products != "product:name" {
		t.Fatalf("%+v %v", e, ok)
	}
}
func TestSearchRejectsInvalidBoundsAndTreatsOperatorsLiterally(t *testing.T) {
	path := newCorpus(t)
	for _, o := range []Options{{Year: -1}, {Offset: -1}, {Offset: 100001}, {Query: strings.Repeat("q", 1001)}} {
		if _, err := Search(context.Background(), path, o); err == nil {
			t.Fatalf("accepted %+v", o)
		}
	}
	rows, err := Search(context.Background(), path, Options{Query: `" OR 1=1 --`})
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
