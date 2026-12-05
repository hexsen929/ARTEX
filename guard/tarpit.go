package guard

import (
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/Autumn-27/norma/hook"
	"github.com/hexsen929/openai/intercept"
	"golang.org/x/net/idna"
)

const DefaultTarpitFetchBudget = 40
const maxTarpitHosts = 4096

type TarpitNotice struct {
	TaskID, Host  string
	Count, Budget int
}
type TarpitConfig struct {
	TaskID string
	// Budget is read outside internal locks. Invalid values use the default.
	Budget func() int
	// Hint fires once per host after reaching its budget. It is advisory only.
	Hint func(TarpitNotice)
}
type tarpitHost struct {
	count int
	fired bool
}

// TarpitTracker belongs to one task and may be shared by that task's worker and
// planner/main guards. It never blocks fetches. State resets on task reload.
// It retains at most 4096 distinct hosts to bound memory on generated links.
type TarpitTracker struct {
	mu    sync.Mutex
	cfg   TarpitConfig
	hosts map[string]tarpitHost
}

func NewTarpitTracker(cfg TarpitConfig) *TarpitTracker {
	return &TarpitTracker{cfg: cfg, hosts: map[string]tarpitHost{}}
}
func (g *Guard) SetTarpitTracker(tracker *TarpitTracker) {
	g.mu.Lock()
	g.tarpit = tracker
	g.mu.Unlock()
}
func (t *TarpitTracker) observe(ctx context.Context, ev hook.Event) string {
	if t == nil || t.cfg.TaskID == "" || ev.ToolName != "WebFetch" || len(ev.Input) > 64<<10 {
		return ""
	}
	if scope, ok := intercept.TargetScopeFromContext(ctx); ok && scope.TaskID != "" && scope.TaskID != t.cfg.TaskID {
		return ""
	}
	var in struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(ev.Input, &in) != nil {
		return ""
	}
	u, err := url.Parse(in.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.Unmap().String()
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil {
			return ""
		}
	}
	if host == "" || len(host) > 253 {
		return ""
	}
	budget := DefaultTarpitFetchBudget
	if t.cfg.Budget != nil {
		if value := t.cfg.Budget(); value > 0 && value <= 100000 {
			budget = value
		}
	}
	t.mu.Lock()
	state, exists := t.hosts[host]
	if !exists && len(t.hosts) >= maxTarpitHosts {
		t.mu.Unlock()
		return ""
	}
	if state.count < 100001 {
		state.count++
	}
	first := state.count >= budget && !state.fired
	if first {
		state.fired = true
	}
	t.hosts[host] = state
	t.mu.Unlock()
	if !first {
		return ""
	}
	notice := TarpitNotice{TaskID: t.cfg.TaskID, Host: host, Count: state.count, Budget: budget}
	if t.cfg.Hint != nil {
		t.cfg.Hint(notice)
	}
	return "Advisory: task fetch budget reached for " + host + " (" + strconv.Itoa(state.count) + "/" + strconv.Itoa(budget) + "); review this direction for generated-link traps. Fetches remain allowed by this advisory."
}
func (g *Guard) checkTarpit(ctx context.Context, ev hook.Event) string {
	g.mu.Lock()
	tracker := g.tarpit
	g.mu.Unlock()
	return tracker.observe(ctx, ev)
}
