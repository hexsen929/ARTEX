package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hexsen929/openai/cvecorpus"
)

const cveAutoSyncKey = "cve_autosync"

type cveManagement struct {
	mu                     sync.Mutex
	running, stopped, auto bool
	override               string
	cancel                 context.CancelFunc
	last                   cvecorpus.SyncResult
	lastAt                 time.Time
	lastError              string
	apiKey                 string
	wake                   chan struct{}
	sync                   func(context.Context, string, cvecorpus.SyncOptions) (cvecorpus.SyncResult, error)
}

// initCVEManagement captures credentials before the startup environment scrub.
// No database or directory is created and no network request runs by default.
func (s *Server) initCVEManagement() {
	c := &cveManagement{apiKey: strings.TrimSpace(os.Getenv("NVD_API_KEY")), wake: make(chan struct{}, 1), sync: cvecorpus.Sync}
	if s.m != nil && s.m.pg != nil {
		if v, _, err := s.m.pg.GetSetting(cveAutoSyncKey); err == nil {
			c.auto = v == "on"
		}
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("OPENAI_CVE_AUTOSYNC"))); v != "" {
		c.override = v
		c.auto = v == "on" || v == "1" || v == "true" || v == "yes"
	}
	s.cveManagement = c
	go s.runCVEAutoSync()
}
func (s *Server) cveContext() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}
func (s *Server) managedCVEPath() (string, error) {
	current := s.dataDir
	for _, part := range []string{"resources", "cve", "cve.db"} {
		current = filepath.Join(current, part)
		st, err := os.Lstat(current)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err == nil && st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("managed CVE path must not contain symlinks")
		}
	}
	return current, nil
}
func (s *Server) existingCVEPath() (string, string, error) {
	path, err := s.managedCVEPath()
	if err != nil {
		return "", "", err
	}
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() {
			return "", "", fmt.Errorf("managed CVE path is not a regular file")
		}
		return path, "managed", nil
	} else if !os.IsNotExist(e) {
		return "", "", e
	}
	d, e := s.offlineDB("redteam/cve.db")
	if e != nil {
		return "", "", fmt.Errorf("CVE corpus is not installed; start a synchronization to create it")
	}
	d.Close()
	return filepath.Join(s.offlineRoot(), "redteam", "cve.db"), "offline", nil
}
func (s *Server) registerCVERoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cve/status", s.cveStatus)
	mux.HandleFunc("GET /api/cve/search", s.cveSearchUI)
	mux.HandleFunc("GET /api/cve/sync", s.cveSyncStatus)
	mux.HandleFunc("POST /api/cve/sync", s.cveSync)
	mux.HandleFunc("POST /api/cve/sync/stop", s.cveSyncStop)
	mux.HandleFunc("GET /api/cve/autosync", s.cveAutoSyncGet)
	mux.HandleFunc("POST /api/cve/autosync", s.cveAutoSyncSet)
}
func (s *Server) cveStatus(w http.ResponseWriter, r *http.Request) {
	path, source, err := s.existingCVEPath()
	if err != nil {
		writeJSON(w, 200, map[string]any{"enabled": false, "total": 0, "hint": err.Error(), "untrusted_reference": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	stats, err := cvecorpus.Stats(ctx, path)
	if err != nil {
		writeErr(w, 503, "CVE corpus is not readable")
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "total": stats.Total, "years": stats.Years, "last_success": stats.LastSuccess, "source": source, "untrusted_reference": true})
}
func (s *Server) cveSearchUI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o := cvecorpus.Options{Query: strings.TrimSpace(q.Get("q")), Vendor: strings.TrimSpace(q.Get("vendor")), Product: strings.TrimSpace(q.Get("product"))}
	for _, v := range []struct {
		key    string
		target *int
	}{{"year", &o.Year}, {"limit", &o.Limit}, {"offset", &o.Offset}} {
		if raw := q.Get(v.key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				writeErr(w, 400, "invalid "+v.key)
				return
			}
			*v.target = n
		}
	}
	path, _, err := s.existingCVEPath()
	if err != nil {
		writeErr(w, 503, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	entries, err := cvecorpus.Search(ctx, path, o)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": entries, "count": len(entries), "untrusted_reference": true})
}
func (s *Server) cveSync(w http.ResponseWriter, r *http.Request) {
	days := 0
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 0 || n > 120 {
			writeErr(w, 400, "days must be in 0..120 (0 resumes the checkpoint)")
			return
		}
		days = n
	}
	if err := s.startCVESync(days); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"started": true, "days": days})
}
func (s *Server) startCVESync(days int) error {
	c := s.cveManagement
	if c == nil {
		return fmt.Errorf("CVE management is not initialized")
	}
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return fmt.Errorf("a CVE synchronization is already running")
	}
	ctx, cancel := context.WithTimeout(s.cveContext(), 45*time.Minute)
	c.running, c.stopped, c.cancel = true, false, cancel
	c.lastError = ""
	c.last = cvecorpus.SyncResult{Days: days}
	c.mu.Unlock()
	go func() {
		result := cvecorpus.SyncResult{Days: days}
		var runErr error
		defer func() {
			cancel()
			c.mu.Lock()
			c.running = false
			c.cancel = nil
			c.last = result
			c.lastAt = time.Now().UTC()
			if runErr != nil {
				c.lastError = runErr.Error()
			}
			c.mu.Unlock()
		}()
		path, err := s.managedCVEPath()
		if err != nil {
			runErr = err
			return
		}
		seed := ""
		if existing, source, e := s.existingCVEPath(); e == nil && source == "offline" {
			seed = existing
		}
		if err = cvecorpus.Prepare(ctx, path, seed); err != nil {
			runErr = err
			return
		}
		result, runErr = c.sync(ctx, path, cvecorpus.SyncOptions{Days: days, APIKey: c.apiKey, Progress: func(progress cvecorpus.SyncResult) { c.mu.Lock(); c.last = progress; c.mu.Unlock() }})
	}()
	return nil
}
func (s *Server) cveSyncStatus(w http.ResponseWriter, r *http.Request) {
	c := s.cveManagement
	if c == nil {
		writeErr(w, 503, "CVE management is not initialized")
		return
	}
	c.mu.Lock()
	out := map[string]any{"running": c.running, "stopped": c.stopped, "autosync": c.auto, "last": c.last, "last_error": c.lastError}
	if !c.lastAt.IsZero() {
		out["last_at"] = c.lastAt.Format(time.RFC3339)
	}
	c.mu.Unlock()
	writeJSON(w, 200, out)
}
func (s *Server) cveSyncStop(w http.ResponseWriter, r *http.Request) {
	c := s.cveManagement
	if c == nil {
		writeErr(w, 503, "CVE management is not initialized")
		return
	}
	c.mu.Lock()
	running := c.running
	if c.cancel != nil {
		c.stopped = true
		c.cancel()
	}
	c.mu.Unlock()
	writeJSON(w, 200, map[string]any{"stopped": running})
}
func (s *Server) cveAutoSyncGet(w http.ResponseWriter, r *http.Request) {
	c := s.cveManagement
	if c == nil {
		writeErr(w, 503, "CVE management is not initialized")
		return
	}
	c.mu.Lock()
	out := map[string]any{"enabled": c.auto, "override": c.override, "interval_hours": 24}
	c.mu.Unlock()
	writeJSON(w, 200, out)
}
func (s *Server) cveAutoSyncSet(w http.ResponseWriter, r *http.Request) {
	c := s.cveManagement
	if c == nil || s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "CVE settings are unavailable")
		return
	}
	var v struct {
		Enabled *bool `json:"enabled"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&v) != nil || v.Enabled == nil {
		writeErr(w, 400, "enabled boolean is required")
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.override != "" {
		writeErr(w, 409, "OPENAI_CVE_AUTOSYNC overrides this setting")
		return
	}
	value := "off"
	if *v.Enabled {
		value = "on"
	}
	if err := s.m.pg.SetSettingContext(r.Context(), cveAutoSyncKey, value); err != nil {
		writeErr(w, 500, "CVE setting could not be saved")
		return
	}
	c.auto = *v.Enabled
	select {
	case c.wake <- struct{}{}:
	default:
	}
	writeJSON(w, 200, map[string]any{"enabled": c.auto})
}
func (s *Server) runCVEAutoSync() {
	c := s.cveManagement
	ctx := s.cveContext()
	initial := time.NewTimer(10 * time.Minute)
	defer initial.Stop()
	select {
	case <-ctx.Done():
		return
	case <-initial.C:
	case <-c.wake:
	}
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		c.mu.Lock()
		enabled := c.auto
		last := c.lastAt
		failed := c.lastError != "" || c.stopped
		running := c.running
		c.mu.Unlock()
		if enabled && !running && (time.Since(last) >= 24*time.Hour || (failed && time.Since(last) >= time.Hour)) {
			// A persisted successful checkpoint prevents a restart causing daily work
			// to run twice. Failed/cancelled runs remain eligible for a later retry.
			recent := false
			if path, _, err := s.existingCVEPath(); err == nil {
				if stats, err := cvecorpus.Stats(ctx, path); err == nil {
					if at, err := time.Parse(time.RFC3339Nano, stats.LastSuccess); err == nil {
						recent = time.Since(at) < 24*time.Hour
					}
				}
			}
			if !recent {
				_ = s.startCVESync(0)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-c.wake:
		}
	}
}
