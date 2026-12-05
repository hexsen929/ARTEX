package proxypool

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type Health struct {
	ID        string    `json:"id"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
	Healthy   bool      `json:"healthy"`
	DelayMS   int       `json:"delay_ms"`
	Failures  int       `json:"failures"`
}

type Status struct {
	Backend          string     `json:"backend"`
	RequestedEnabled bool       `json:"requested_enabled"`
	Enabled          bool       `json:"enabled"`
	Auto             bool       `json:"auto"`
	State            string     `json:"state"`
	Error            string     `json:"error,omitempty"`
	CurrentID        string     `json:"current_id,omitempty"`
	PinnedID         string     `json:"pinned_id,omitempty"`
	SelectedAt       time.Time  `json:"selected_at,omitempty"`
	CheckedAt        time.Time  `json:"checked_at,omitempty"`
	Nodes            []NodeView `json:"nodes"`
	Health           []Health   `json:"health"`
}

// Manager serializes process replacement, selection and health state. Applying
// a bad edit keeps the previous process, configuration and egress intact.
type Manager struct {
	opMu         sync.Mutex
	mu           sync.RWMutex
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	root         string
	config       Config
	process      *coreProcess
	health       map[string]Health
	current      string
	selectedAt   time.Time
	checkedAt    time.Time
	lastError    string
	apply        func(string) error
	store        func(context.Context, Config) error
	deny         *http.Server
	denyEndpoint string
	closed       bool
}

func New(ctx context.Context, root string, apply func(string) error, store func(context.Context, Config) error) (*Manager, error) {
	if apply == nil {
		return nil, errors.New("proxy endpoint callback is required")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("cannot create fail-closed proxy listener")
	}
	child, cancel := context.WithCancel(ctx)
	m := &Manager{ctx: child, cancel: cancel, done: make(chan struct{}), root: root, config: DefaultConfig(), health: map[string]Health{}, apply: apply, store: store, denyEndpoint: "http://" + listener.Addr().String()}
	m.deny = &http.Server{ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		http.Error(w, "OpenAI proxy pool unavailable; outbound request blocked", http.StatusServiceUnavailable)
	})}
	go func() { _ = m.deny.Serve(listener) }()
	go m.loop()
	return m, nil
}

func (m *Manager) Config() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.config
	c.Nodes = append([]Node{}, c.Nodes...)
	c.Subscriptions = append([]Subscription{}, c.Subscriptions...)
	return c
}

func (m *Manager) Snapshot() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := Status{RequestedEnabled: m.config.Enabled, Enabled: m.process != nil && m.process.alive(), Auto: m.config.Auto, State: "disabled", Error: m.lastError, CurrentID: m.current, PinnedID: m.config.PinnedID, SelectedAt: m.selectedAt, CheckedAt: m.checkedAt, Nodes: []NodeView{}, Health: []Health{}}
	s.Backend = "mihomo"
	if UsesNative(m.config) {
		s.Backend = "native"
	}
	if s.RequestedEnabled {
		s.State = "unavailable"
		if s.Enabled {
			s.State = "ready"
			if s.CurrentID == "" {
				s.State = "exhausted"
			}
		}
	}
	for _, n := range m.config.Nodes {
		s.Nodes = append(s.Nodes, ViewNode(n))
		if h, ok := m.health[n.ID]; ok {
			s.Health = append(s.Health, h)
		}
	}
	return s
}

func (m *Manager) selectedEndpoint(p *coreProcess, c Config) string {
	if !c.Enabled {
		return ""
	}
	if p == nil || !p.alive() || p.endpoint == "" {
		return m.denyEndpoint
	}
	return p.endpoint
}

func (m *Manager) operationContext(ctx context.Context) (context.Context, func()) {
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	return child, func() { stop(); cancel() }
}

// Restore is startup-only. If an enabled saved pool cannot start, it installs a
// rejecting local proxy instead of falling back to the host's direct route.
func (m *Manager) Restore(ctx context.Context, c Config) error {
	if err := m.Configure(ctx, c); err != nil {
		if m.ctx.Err() != nil {
			return err
		}
		if c.Enabled {
			m.opMu.Lock()
			defer m.opMu.Unlock()
			if applyErr := m.apply(m.denyEndpoint); applyErr != nil {
				return errors.New("cannot install proxy-pool failure barrier")
			}
			m.mu.Lock()
			m.config = c
			m.lastError = err.Error()
			m.mu.Unlock()
		}
		return err
	}
	return nil
}

func (m *Manager) Configure(ctx context.Context, c Config) error {
	ctx, cancel := m.operationContext(ctx)
	defer cancel()
	c, err := Normalize(c)
	if err != nil {
		return err
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.RLock()
	old := m.process
	oldCfg := m.config
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return errors.New("proxy pool is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var candidate *coreProcess
	checks := map[string]Health{}
	selected := ""
	if c.Enabled {
		candidate, err = launchCore(m.ctx, m.root, c)
		if err != nil {
			return err
		}
		checks = checkNodes(ctx, candidate, c, checks)
		selected = chooseNode(c, checks, "", false)
		if err = candidate.selectNode(ctx, selected); err != nil {
			candidate.stop()
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		if candidate != nil {
			candidate.stop()
		}
		return err
	}
	endpoint := m.selectedEndpoint(candidate, c)
	if err = m.apply(endpoint); err != nil {
		rollbackErr := m.apply(m.selectedEndpoint(old, oldCfg))
		if candidate != nil {
			candidate.stop()
		}
		if rollbackErr != nil {
			return errors.New("proxy-pool egress update and rollback failed")
		}
		return errors.New("cannot apply proxy-pool egress")
	}
	if m.store != nil {
		if err = m.store(ctx, c); err != nil {
			rollbackErr := m.apply(m.selectedEndpoint(old, oldCfg))
			if candidate != nil {
				candidate.stop()
			}
			if rollbackErr != nil {
				return errors.New("proxy configuration save and egress rollback failed")
			}
			return errors.New("proxy configuration could not be saved; previous pool retained")
		}
	}
	m.mu.Lock()
	m.config = c
	m.process = candidate
	m.health = checks
	m.current = selected
	m.selectedAt = time.Now()
	m.checkedAt = time.Now()
	m.lastError = ""
	m.mu.Unlock()
	if old != nil {
		old.stop()
	}
	return nil
}

func checkNodes(ctx context.Context, p *coreProcess, c Config, previous map[string]Health) map[string]Health {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var mu sync.Mutex
	out := map[string]Health{}
	for id, h := range previous {
		// A bounded batch may not reach every node in a large subscription.
		// Old success must not keep a node eligible indefinitely.
		if time.Since(h.CheckedAt) > time.Duration(2*c.HealthIntervalSeconds)*time.Second {
			h.Healthy = false
		}
		out[id] = h
	}
	sem := make(chan struct{}, 16)
	var wg sync.WaitGroup
	for _, n := range c.Nodes {
		if n.Disabled {
			continue
		}
		n := n
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			probe, cancel := context.WithTimeout(ctx, time.Duration(c.HealthTimeoutMS+500)*time.Millisecond)
			defer cancel()
			delay, err := p.delay(probe, n, c)
			mu.Lock()
			h := out[n.ID]
			h.ID = n.ID
			h.CheckedAt = time.Now()
			h.Healthy = err == nil
			h.DelayMS = delay
			if err != nil {
				h.Failures++
			} else {
				h.Failures = 0
			}
			out[n.ID] = h
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func chooseNode(c Config, health map[string]Health, current string, rotate bool) string {
	if c.PinnedID != "" {
		h := health[c.PinnedID]
		if h.Healthy {
			return c.PinnedID
		}
		return ""
	}
	ids := []string{}
	for _, n := range c.Nodes {
		if !n.Disabled && health[n.ID].Healthy {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		if c.Exhaustion == "keep_last" {
			return current
		}
		return ""
	}
	if current != "" && !rotate {
		for _, id := range ids {
			if id == current {
				return current
			}
		}
	}
	for i, id := range ids {
		if id == current {
			return ids[(i+1)%len(ids)]
		}
	}
	return ids[0]
}

func (m *Manager) checkLocked(ctx context.Context, rotate bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	c := m.config
	p := m.process
	old := m.current
	previous := m.health
	m.mu.RUnlock()
	if !c.Enabled {
		return errors.New("proxy pool is disabled")
	}
	if p == nil || !p.alive() {
		if err := m.apply(m.denyEndpoint); err != nil {
			return errors.New("cannot apply proxy-pool failure barrier")
		}
		m.mu.Lock()
		m.current = ""
		m.lastError = "proxy runtime is unavailable; outbound traffic is blocked"
		m.mu.Unlock()
		return errors.New("proxy runtime is unavailable")
	}
	checks := checkNodes(ctx, p, c, previous)
	if err := ctx.Err(); err != nil {
		return err
	}
	next := old
	if c.Auto || rotate || c.PinnedID != "" {
		next = chooseNode(c, checks, old, rotate)
	} else if old == "" || (!checks[old].Healthy && c.Exhaustion == "fail_closed") {
		next = ""
	}
	if next != old || rotate {
		previousEndpoint := m.selectedEndpoint(p, c)
		if rotate && next != "" {
			for _, n := range c.Nodes {
				if n.ID == next && (strings.Contains(n.Username, "{session}") || strings.Contains(n.Password, "{session}")) {
					if err := p.renewSession(ctx, c); err != nil {
						return err
					}
					break
				}
			}
		}
		if err := p.selectNode(ctx, next); err != nil {
			_ = m.apply(m.denyEndpoint)
			m.mu.Lock()
			m.lastError = "proxy selection failed; outbound traffic is blocked"
			m.current = ""
			m.health = checks
			m.checkedAt = time.Now()
			m.mu.Unlock()
			return err
		}
		if err := m.apply(m.selectedEndpoint(p, c)); err != nil {
			_ = p.selectNode(ctx, old)
			if rollbackErr := m.apply(previousEndpoint); rollbackErr != nil {
				_ = m.apply(m.denyEndpoint)
				return errors.New("proxy-pool egress update and rollback failed")
			}
			return errors.New("cannot apply proxy-pool egress")
		}
	}
	m.mu.Lock()
	m.health = checks
	m.checkedAt = time.Now()
	m.current = next
	m.lastError = ""
	if next != old || rotate {
		m.selectedAt = time.Now()
	}
	m.mu.Unlock()
	if next == "" {
		return ErrExhausted
	}
	return nil
}

func (m *Manager) Check(ctx context.Context) error {
	ctx, cancel := m.operationContext(ctx)
	defer cancel()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.checkLocked(ctx, false)
}

// Control changes only pool state. Agent callers cannot edit subscriptions,
// credentials, the mihomo executable or the configured exhaustion policy.
func (m *Manager) Control(ctx context.Context, action, id string) error {
	ctx, cancel := m.operationContext(ctx)
	defer cancel()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.RLock()
	c := m.config
	p := m.process
	m.mu.RUnlock()
	if !c.Enabled || p == nil || !p.alive() {
		return errors.New("proxy pool is not running")
	}
	switch action {
	case "rotate":
		if c.PinnedID != "" {
			return errors.New("unpin the fixed node before rotating")
		}
		return m.checkLocked(ctx, true)
	case "check":
		return m.checkLocked(ctx, false)
	case "auto_on":
		c.Auto = true
	case "auto_off":
		c.Auto = false
	case "pin":
		found := false
		for _, n := range c.Nodes {
			if n.ID == id && !n.Disabled {
				found = true
			}
		}
		if !found {
			return errors.New("node does not exist or is disabled")
		}
		c.PinnedID = id
	case "unpin":
		c.PinnedID = ""
	default:
		return errors.New("unsupported proxy-pool action")
	}
	if m.store != nil {
		if err := m.store(ctx, c); err != nil {
			return errors.New("cannot save proxy-pool control state")
		}
	}
	m.mu.Lock()
	m.config = c
	m.mu.Unlock()
	if action == "pin" || action == "unpin" || action == "auto_on" {
		return m.checkLocked(ctx, false)
	}
	return nil
}

func (m *Manager) loop() {
	defer close(m.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			m.opMu.Lock()
			m.mu.Lock()
			p := m.process
			m.process = nil
			m.closed = true
			m.mu.Unlock()
			if p != nil {
				p.stop()
			}
			_ = m.deny.Close()
			m.opMu.Unlock()
			return
		case <-ticker.C:
			m.mu.RLock()
			c := m.config
			checked := m.checkedAt
			selected := m.selectedAt
			p := m.process
			m.mu.RUnlock()
			if !c.Enabled {
				continue
			}
			if p != nil && !p.alive() {
				m.opMu.Lock()
				_ = m.checkLocked(m.ctx, false)
				m.opMu.Unlock()
				continue
			}
			if p == nil || time.Since(checked) < time.Duration(c.HealthIntervalSeconds)*time.Second {
				continue
			}
			rotate := c.Auto && c.PinnedID == "" && c.RotateSeconds > 0 && time.Since(selected) >= time.Duration(c.RotateSeconds)*time.Second
			if c.Auto && c.PinnedID == "" && !rotate {
				m.mu.RLock()
				current := m.current
				m.mu.RUnlock()
				for _, n := range c.Nodes {
					if n.ID == current && n.StickyMinutes > 0 && time.Since(selected) >= time.Duration(n.StickyMinutes)*time.Minute {
						rotate = true
					}
				}
			}
			m.opMu.Lock()
			_ = m.checkLocked(m.ctx, rotate)
			m.opMu.Unlock()
		}
	}
}

func (m *Manager) Close() { m.cancel(); <-m.done }

func (m *Manager) Done() <-chan struct{} { return m.done }

// SortedNodeIDs is useful to callers that must compare membership without
// inspecting or logging credentials.
func SortedNodeIDs(nodes []Node) []string {
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	sort.Strings(ids)
	return ids
}
