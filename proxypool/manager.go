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
	Checking  bool      `json:"checking,omitempty"`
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
	probeJobs    map[uint64]context.CancelFunc
	probeActive  map[string]bool
	probeSlots   chan struct{}
	runtimeSlots chan struct{}
	checkCancel  context.CancelFunc
	probeSeq     uint64
	generation   uint64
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
	m := &Manager{ctx: child, cancel: cancel, done: make(chan struct{}), root: root, config: DefaultConfig(), health: map[string]Health{}, probeJobs: map[uint64]context.CancelFunc{}, probeActive: map[string]bool{}, probeSlots: make(chan struct{}, 16), runtimeSlots: make(chan struct{}, 2), apply: apply, store: store, denyEndpoint: "http://" + listener.Addr().String()}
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
	oldHealth := cloneHealth(m.health)
	oldCurrent := m.current
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return errors.New("proxy pool is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var candidate *coreProcess
	checks := recentNodeHealth(oldCfg, c, oldHealth, time.Now())
	selected := ""
	asyncIDs := []string{}
	if c.Enabled {
		candidate, err = launchCore(m.ctx, m.root, c)
		if err != nil {
			return err
		}
		if oldCfg.Enabled && old != nil && old.alive() {
			// Replacing a live pool must not wait for the slowest member. Reuse
			// known-good results, fail closed if the current node was removed or
			// is unhealthy, and probe the remaining nodes in the background.
			selected = chooseNode(c, checks, oldCurrent, false)
			for _, n := range c.Nodes {
				if !n.Disabled && !checks[n.ID].Healthy {
					asyncIDs = append(asyncIDs, n.ID)
				}
			}
		} else if hasHealthyNode(c, checks) {
			selected = chooseNode(c, checks, oldCurrent, false)
			for _, n := range c.Nodes {
				if !n.Disabled && !checks[n.ID].Healthy {
					asyncIDs = append(asyncIDs, n.ID)
				}
			}
		} else {
			checks = checkNodes(ctx, candidate, c, checks)
			selected = chooseNode(c, checks, oldCurrent, false)
		}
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
	m.cancelProbeJobsLocked()
	m.generation++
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
	if len(asyncIDs) > 0 {
		_ = m.StartChecks(asyncIDs)
	}
	return nil
}

func cloneHealth(in map[string]Health) map[string]Health {
	out := make(map[string]Health, len(in))
	for id, h := range in {
		out[id] = h
	}
	return out
}

func recentNodeHealth(oldConfig, nextConfig Config, health map[string]Health, now time.Time) map[string]Health {
	previous := make(map[string]Node, len(oldConfig.Nodes))
	for _, node := range oldConfig.Nodes {
		previous[node.ID] = node
	}
	maxAge := 2 * time.Duration(nextConfig.HealthIntervalSeconds) * time.Second
	if maxAge <= 0 {
		maxAge = 2 * time.Minute
	}
	out := make(map[string]Health)
	for _, node := range nextConfig.Nodes {
		old, ok := previous[node.ID]
		if !ok {
			continue
		}
		old.Disabled, node.Disabled = false, false
		if old != node {
			continue
		}
		h, ok := health[node.ID]
		if !ok || h.CheckedAt.IsZero() || now.Sub(h.CheckedAt) < 0 || now.Sub(h.CheckedAt) > maxAge {
			continue
		}
		h.Checking = false
		out[node.ID] = h
	}
	return out
}

func hasHealthyNode(c Config, health map[string]Health) bool {
	for _, n := range c.Nodes {
		if !n.Disabled && health[n.ID].Healthy {
			if c.PinnedID == "" || c.PinnedID == n.ID {
				return true
			}
		}
	}
	return false
}

func (m *Manager) cancelProbeJobsLocked() {
	for id, cancel := range m.probeJobs {
		cancel()
		delete(m.probeJobs, id)
	}
	for id := range m.probeActive {
		h := m.health[id]
		h.Checking = false
		m.health[id] = h
		delete(m.probeActive, id)
	}
}

// StartChecks marks the requested nodes as testing and returns without waiting
// for network timeouts. Results are committed one node at a time, so callers
// can poll Snapshot and use a successful node while slower nodes are still
// being checked.
func (m *Manager) StartChecks(ids []string) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return errors.New("proxy pool is closed")
	}
	c := m.config
	nodesByID := make(map[string]Node, len(c.Nodes))
	for _, n := range c.Nodes {
		nodesByID[n.ID] = n
	}
	if len(ids) == 0 {
		ids = make([]string, 0, len(c.Nodes))
		for _, n := range c.Nodes {
			ids = append(ids, n.ID)
		}
	}
	unique := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, ok := nodesByID[id]; !ok {
			m.mu.Unlock()
			return errors.New("proxy node not found")
		}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		m.mu.Unlock()
		return errors.New("no proxy nodes to check")
	}
	nodes := make([]Node, 0, len(unique))
	for _, id := range unique {
		if m.probeActive[id] {
			continue
		}
		n := nodesByID[id]
		nodes = append(nodes, n)
		m.probeActive[id] = true
		h := m.health[id]
		h.ID = id
		h.Checking = true
		m.health[id] = h
	}
	if len(nodes) == 0 {
		m.mu.Unlock()
		return errors.New("proxy nodes are already being checked")
	}
	if m.checkCancel != nil {
		m.checkCancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.probeSeq++
	jobID := m.probeSeq
	m.probeJobs[jobID] = cancel
	generation := m.generation
	process := m.process
	active := c.Enabled && process != nil && process.alive()
	m.mu.Unlock()

	go m.runProbeBatch(ctx, jobID, generation, c, process, active, nodes)
	return nil
}

func (m *Manager) runProbeBatch(ctx context.Context, jobID, generation uint64, c Config, live *coreProcess, useLive bool, nodes []Node) {
	defer func() {
		m.mu.Lock()
		delete(m.probeJobs, jobID)
		m.mu.Unlock()
	}()

	liveNodes := make([]Node, 0, len(nodes))
	temporaryNodes := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		if useLive && !n.Disabled {
			liveNodes = append(liveNodes, n)
		} else {
			temporaryNodes = append(temporaryNodes, n)
		}
	}
	var temporary *coreProcess
	var temporaryErr error
	if len(temporaryNodes) > 0 {
		select {
		case m.runtimeSlots <- struct{}{}:
			defer func() { <-m.runtimeSlots }()
		case <-ctx.Done():
			return
		}
		probeConfig := c
		probeConfig.Enabled = true
		probeConfig.Auto = false
		probeConfig.PinnedID = ""
		probeConfig.Nodes = append([]Node{}, temporaryNodes...)
		for i := range probeConfig.Nodes {
			probeConfig.Nodes[i].Disabled = false
		}
		temporary, temporaryErr = launchCore(ctx, m.root, probeConfig)
		if temporaryErr == nil {
			defer temporary.stop()
		}
	}

	var wg sync.WaitGroup
	check := func(n Node, process *coreProcess) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case m.probeSlots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-m.probeSlots }()
			if process == nil {
				m.finishProbe(generation, n, 0, temporaryErr, nil)
				return
			}
			probeCtx, cancel := context.WithTimeout(ctx, time.Duration(c.HealthTimeoutMS+500)*time.Millisecond)
			defer cancel()
			delay, err := process.delay(probeCtx, n, c)
			m.finishProbe(generation, n, delay, err, liveIf(useLive, live, process))
		}()
	}
	for _, n := range liveNodes {
		check(n, live)
	}
	for _, n := range temporaryNodes {
		check(n, temporary)
	}
	wg.Wait()
}

func liveIf(useLive bool, live, checked *coreProcess) *coreProcess {
	if useLive && live == checked {
		return live
	}
	return nil
}

func (m *Manager) finishProbe(generation uint64, node Node, delay int, probeErr error, checkedLive *coreProcess) {
	m.mu.Lock()
	if generation != m.generation || !m.probeActive[node.ID] || m.closed {
		m.mu.Unlock()
		return
	}
	h := m.health[node.ID]
	h.ID = node.ID
	h.Checking = false
	h.CheckedAt = time.Now()
	h.DelayMS = delay
	h.Healthy = probeErr == nil
	if probeErr != nil {
		h.Failures++
	} else {
		h.Failures = 0
	}
	m.health[node.ID] = h
	delete(m.probeActive, node.ID)
	c := m.config
	p := m.process
	current := m.current
	canSelect := checkedLive != nil && checkedLive == p && c.Enabled && p.alive()
	checks := cloneHealth(m.health)
	m.mu.Unlock()

	if !canSelect {
		return
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.RLock()
	if generation != m.generation || m.process != p || m.closed || !m.config.Enabled {
		m.mu.RUnlock()
		return
	}
	c = m.config
	current = m.current
	checks = cloneHealth(m.health)
	m.mu.RUnlock()
	next := current
	if c.PinnedID != "" {
		pinnedHealth := checks[c.PinnedID]
		if pinnedHealth.Healthy {
			next = c.PinnedID
		} else if current == c.PinnedID {
			next = ""
		}
	} else if current == "" {
		next = chooseNode(c, checks, current, false)
	} else if !checks[current].Healthy && c.Exhaustion == "fail_closed" {
		if c.Auto {
			next = chooseNode(c, checks, current, false)
		} else {
			next = ""
		}
	}
	if next == current {
		return
	}
	applyCtx, cancel := context.WithTimeout(m.ctx, 3*time.Second)
	defer cancel()
	if err := p.selectNode(applyCtx, next); err != nil {
		_ = m.apply(m.denyEndpoint)
		m.mu.Lock()
		if m.process == p && m.generation == generation {
			m.current = ""
			m.lastError = "proxy selection failed; outbound traffic is blocked"
		}
		m.mu.Unlock()
		return
	}
	if err := m.apply(m.selectedEndpoint(p, c)); err != nil {
		_ = p.selectNode(applyCtx, current)
		m.mu.Lock()
		if m.process == p && m.generation == generation {
			m.lastError = "cannot apply proxy-pool egress"
		}
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	if m.process == p && m.generation == generation {
		m.current = next
		m.lastError = ""
		m.selectedAt = time.Now()
	}
	m.mu.Unlock()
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
			for _, n := range c.Nodes {
				if n.ID == current && !n.Disabled {
					return current
				}
			}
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
	previous := cloneHealth(m.health)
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
	checkCtx, cancelCheck := context.WithCancel(ctx)
	m.mu.Lock()
	m.checkCancel = cancelCheck
	m.mu.Unlock()
	checks := checkNodes(checkCtx, p, c, previous)
	checkErr := checkCtx.Err()
	cancelCheck()
	m.mu.Lock()
	m.checkCancel = nil
	m.mu.Unlock()
	if checkErr != nil {
		return checkErr
	}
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
			m.cancelProbeJobsLocked()
			if m.checkCancel != nil {
				m.checkCancel()
				m.checkCancel = nil
			}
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
			if !c.Enabled || m.hasActiveProbes() {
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

func (m *Manager) hasActiveProbes() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.probeActive) > 0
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
