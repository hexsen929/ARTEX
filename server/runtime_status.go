package server

import (
	"context"
	"math"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const resourceSampleInterval = 5 * time.Second
const resourceHistoryWindow = time.Minute

type resourcePoint struct {
	At            time.Time `json:"at"`
	CPUPercent    *float64  `json:"cpu_percent"`
	MemoryPercent *float64  `json:"memory_percent"`
	DiskPercent   *float64  `json:"disk_percent"`
	MemoryUsed    uint64    `json:"memory_used_bytes,omitempty"`
	MemoryTotal   uint64    `json:"memory_total_bytes,omitempty"`
	DiskUsed      uint64    `json:"disk_used_bytes,omitempty"`
	DiskTotal     uint64    `json:"disk_total_bytes,omitempty"`
	Unavailable   []string  `json:"unavailable,omitempty"`
}

type hostResourceCounters struct {
	cpuTotal, cpuIdle       uint64
	cpuCounters             bool
	cpuPercent              *float64
	memoryUsed, memoryTotal uint64
	diskUsed, diskTotal     uint64
}

type hostResourceReader func(context.Context, string) hostResourceCounters

// Host telemetry subprocesses need no application credentials or task context.
// Keep only OS lookup/temp variables (Windows requires SystemRoot).
func resourceCommand(ctx context.Context, program string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, program, args...)
	command.Env = []string{"LANG=C", "LC_ALL=C"}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR":
			command.Env = append(command.Env, entry)
		}
	}
	return command
}

type runtimeSampler struct {
	started  time.Time
	path     string
	read     hostResourceReader
	interval time.Duration
	done     chan struct{}
	mu       sync.RWMutex
	last     hostResourceCounters
	have     bool
	rows     []resourcePoint
}

// Sampling belongs to the server context, not an HTTP request. Polling the
// sidebar only copies bounded cached data and never launches system commands.
func newRuntimeSampler(ctx context.Context, path string) *runtimeSampler {
	return newRuntimeSamplerWithReader(ctx, path, resourceSampleInterval, readHostResourceCounters)
}

func newRuntimeSamplerWithReader(ctx context.Context, path string, interval time.Duration, read hostResourceReader) *runtimeSampler {
	s := &runtimeSampler{started: time.Now(), path: path, read: read, interval: interval, done: make(chan struct{})}
	go s.run(ctx)
	return s
}

func (s *runtimeSampler) run(ctx context.Context) {
	defer close(s.done)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		sampleCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		raw := s.read(sampleCtx, s.path)
		cancel()
		if ctx.Err() != nil {
			return
		}
		s.record(time.Now(), raw)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func resourceRatio(used, total uint64) *float64 {
	if total == 0 {
		return nil
	}
	value := 100 * float64(min(used, total)) / float64(total)
	return &value
}

func resourcePercent(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	clamped := math.Max(0, math.Min(100, *value))
	return &clamped
}

func (s *runtimeSampler) record(now time.Time, raw hostResourceCounters) {
	s.mu.Lock()
	defer s.mu.Unlock()
	point := resourcePoint{At: now.UTC(), CPUPercent: resourcePercent(raw.cpuPercent),
		MemoryUsed: min(raw.memoryUsed, raw.memoryTotal), MemoryTotal: raw.memoryTotal,
		DiskUsed: min(raw.diskUsed, raw.diskTotal), DiskTotal: raw.diskTotal}
	if raw.cpuCounters && s.have && s.last.cpuCounters && raw.cpuTotal > s.last.cpuTotal && raw.cpuIdle >= s.last.cpuIdle {
		total := raw.cpuTotal - s.last.cpuTotal
		idle := raw.cpuIdle - s.last.cpuIdle
		point.CPUPercent = resourceRatio(total-min(idle, total), total)
	}
	point.MemoryPercent = resourceRatio(point.MemoryUsed, point.MemoryTotal)
	point.DiskPercent = resourceRatio(point.DiskUsed, point.DiskTotal)
	if point.CPUPercent == nil {
		point.Unavailable = append(point.Unavailable, "cpu")
	}
	if point.MemoryPercent == nil {
		point.Unavailable = append(point.Unavailable, "memory")
	}
	if point.DiskPercent == nil {
		point.Unavailable = append(point.Unavailable, "disk")
	}
	s.last, s.have = raw, true
	cutoff := now.Add(-resourceHistoryWindow)
	keep := 0
	for keep < len(s.rows) && s.rows[keep].At.Before(cutoff) {
		keep++
	}
	s.rows = append(s.rows[keep:], point)
	// The count bound also covers a clock adjustment or a short test interval.
	const maxResourcePoints = 13
	if len(s.rows) > maxResourcePoints {
		s.rows = s.rows[len(s.rows)-maxResourcePoints:]
	}
}

func (s *runtimeSampler) snapshot(now time.Time) map[string]any {
	out := map[string]any{"status": "warming_up", "interval_seconds": int(resourceSampleInterval.Seconds()),
		"window_seconds": int(resourceHistoryWindow.Seconds()), "platform": runtime.GOOS, "history": []resourcePoint{}}
	if s == nil {
		out["status"] = "unavailable"
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out["uptime_seconds"] = max(0, int64(now.Sub(s.started).Seconds()))
	rows := make([]resourcePoint, 0, len(s.rows))
	for _, row := range s.rows {
		if !row.At.Before(now.Add(-resourceHistoryWindow)) {
			rows = append(rows, row)
		}
	}
	out["history"] = rows
	if s.have && len(rows) == 0 {
		out["status"] = "stale"
	}
	if len(rows) > 0 {
		latest := rows[len(rows)-1]
		out["current"] = latest
		out["status"] = "ok"
		if len(latest.Unavailable) > 0 {
			out["status"] = "partial"
		}
		if now.Sub(latest.At) > 3*resourceSampleInterval {
			out["status"] = "stale"
		}
	}
	return out
}

func (s *Server) systemResources(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.runtimeStatus.snapshot(time.Now()))
}

func (s *Server) sidebarStatus(w http.ResponseWriter, r *http.Request) {
	// Deliberately excludes task descriptions, credentials, hostnames and paths.
	counts := map[string]int{"total": 0, "running": 0, "queued": 0, "paused": 0, "terminal": 0}
	if s.m != nil {
		for _, task := range s.m.List() {
			counts["total"]++
			lifecycle := task.lifecycleSnapshot()
			switch {
			case isTerminalStatus(lifecycle.Status):
				counts["terminal"]++
			case lifecycle.Queued:
				counts["queued"]++
			case lifecycle.Paused:
				counts["paused"]++
			case s.engine != nil && s.engine.Started(task.ID):
				counts["running"]++
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"tasks": counts, "resources": s.runtimeStatus.snapshot(time.Now())})
}
