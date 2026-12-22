package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/traffic"
	"github.com/hexsen929/openai/tunnel"
)

type taskTunnelLister interface {
	ListByTask(context.Context, int64) ([]*db.TunnelRecord, error)
}

type taskProxyInstance struct {
	forward *taskRouteForwarder
	capture *traffic.Traffic
}

// taskProxyManager owns one stable, non-recording forwarder per used task and,
// only while capture is enabled, a child MITM feeding the shared recorder.
type taskProxyManager struct {
	mu        sync.Mutex
	dir       string
	store     taskTunnelLister
	global    func() string
	recorder  func() *traffic.Traffic
	instances map[int64]*taskProxyInstance
	closed    bool
}

type TaskProxyRoute struct {
	Mode         string `json:"mode"` // direct | global | tunnel | blocked
	ExposureMode string `json:"exposure_mode,omitempty"`
	TunnelID     int64  `json:"tunnel_id,omitempty"`
	Address      string `json:"address,omitempty"` // never carries credentials
	Error        string `json:"error,omitempty"`
	Capture      bool   `json:"capture"`
}

func newTaskProxyManager(dir string, store taskTunnelLister, global func() string, recorder func() *traffic.Traffic) *taskProxyManager {
	return &taskProxyManager{dir: filepath.Join(dir, "traffic-tasks"), store: store, global: global, recorder: recorder, instances: make(map[int64]*taskProxyInstance)}
}

// The newest non-stopped SOCKS binding is authoritative, including while it is
// deploying or failed. An old healthy tunnel must not silently replace it.
func selectedTaskTunnel(records []*db.TunnelRecord) *db.TunnelRecord {
	var selected *db.TunnelRecord
	for _, record := range records {
		if record == nil || record.Kind != tunnel.KindSocks || record.State == db.TunnelStopped {
			continue
		}
		if selected == nil || record.ID > selected.ID {
			selected = record
		}
	}
	return selected
}

func taskTunnelUpstream(records []*db.TunnelRecord, global string) (string, int64, error) {
	record := selectedTaskTunnel(records)
	if record == nil {
		return global, 0, nil
	}
	if record.State != db.TunnelAlive {
		return "", record.ID, errors.New("任务绑定的 SOCKS 隧道未就绪，已阻止回落其他出口")
	}
	var plan tunnel.Plan
	if json.Unmarshal(record.DeployParams, &plan) != nil || plan.SocksPort < 1 || plan.SocksPort > 65535 {
		return "", record.ID, errors.New("任务绑定的 SOCKS 隧道参数不可用，已阻止回落其他出口")
	}
	if plan.TaskID != record.TaskID || plan.Kind != record.Kind || plan.Adapter != record.Adapter {
		return "", record.ID, errors.New("任务绑定的 SOCKS 隧道台账与部署参数不一致")
	}
	u := &url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(plan.SocksPort))}
	switch record.Adapter {
	case tunnel.AdapterChisel:
	case tunnel.AdapterSuo5:
		if plan.AuthUser == "" || plan.AuthPass == "" {
			return "", record.ID, errors.New("任务绑定的 SOCKS 隧道凭据不可用")
		}
		u.User = url.UserPassword(plan.AuthUser, plan.AuthPass)
	default:
		return "", record.ID, errors.New("任务绑定的 SOCKS 隧道适配器不受支持")
	}
	return u.String(), record.ID, nil
}

func (m *taskProxyManager) resolve(ctx context.Context, taskID int64) (string, int64, error) {
	if taskID <= 0 {
		return "", 0, errors.New("任务 id 无效")
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if m.store == nil {
		return "", 0, errors.New("任务隧道台账不可用")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	records, err := m.store.ListByTask(ctx, taskID)
	if err != nil {
		return "", 0, errors.New("任务隧道台账读取失败，已阻止回落其他出口")
	}
	global := ""
	if m.global != nil {
		global = m.global()
	}
	return taskTunnelUpstream(records, global)
}

func (m *taskProxyManager) ForTask(ctx context.Context, taskID int64, capture bool) (string, string, error) {
	if taskID <= 0 {
		return "", "", errors.New("任务 id 无效")
	}
	// Reject a failed binding before creating listeners or invoking a model.
	if _, _, err := m.resolve(ctx, taskID); err != nil {
		return "", "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return "", "", errors.New("task proxy manager is closed")
	}
	instance := m.instances[taskID]
	if instance == nil {
		forward, err := newTaskRouteForwarder(func(ctx context.Context) (string, error) {
			upstream, _, err := m.resolve(ctx, taskID)
			return upstream, err
		})
		if err != nil {
			return "", "", errors.New("无法创建任务代理监听")
		}
		instance = &taskProxyInstance{forward: forward}
		m.instances[taskID] = instance
	}
	if !capture {
		return instance.forward.Addr(), "", nil
	}
	if instance.capture == nil {
		if m.recorder == nil || m.recorder() == nil {
			m.discardInstanceLocked(taskID, instance)
			return "", "", errors.New("共享流量录制器不可用")
		}
		// Reserve an available loopback address. The proxy library owns its own
		// bind, so release the reservation immediately before starting it, then
		// wait for readiness; a bind race is a failure, never a direct fallback.
		reservation, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			m.discardInstanceLocked(taskID, instance)
			return "", "", errors.New("任务录制代理端口不可用")
		}
		address := reservation.Addr().String()
		_ = reservation.Close()
		child, err := m.recorder().OpenProxy(filepath.Join(m.dir, strconv.FormatInt(taskID, 10)), address)
		if err != nil {
			m.discardInstanceLocked(taskID, instance)
			return "", "", errors.New("无法创建任务录制代理")
		}
		if err := child.SetUpstreamProxy(instance.forward.Addr()); err != nil {
			_ = child.Close()
			m.discardInstanceLocked(taskID, instance)
			return "", "", errors.New("无法配置任务录制代理上游")
		}
		started := make(chan error, 1)
		go func() { started <- child.Start() }()
		deadline := time.Now().Add(3 * time.Second)
		ready := false
		for time.Now().Before(deadline) {
			select {
			case <-started:
				_ = child.Close()
				m.discardInstanceLocked(taskID, instance)
				return "", "", errors.New("任务录制代理监听失败")
			default:
			}
			conn, err := net.DialTimeout("tcp4", address, 50*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				ready = true
				break
			}
			if ctx.Err() != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !ready {
			_ = child.Close()
			m.discardInstanceLocked(taskID, instance)
			return "", "", errors.New("任务录制代理启动超时")
		}
		instance.capture = child
	}
	return instance.capture.ProxyAddr(), instance.capture.CACertPath(), nil
}

// discardInstanceLocked is called only with m.mu held, during construction
// failures before the listener is returned to any caller.
func (m *taskProxyManager) discardInstanceLocked(taskID int64, instance *taskProxyInstance) {
	if m.instances[taskID] == instance {
		delete(m.instances, taskID)
	}
	if instance == nil {
		return
	}
	if instance.capture != nil {
		_ = instance.capture.Close()
	}
	if instance.forward != nil {
		_ = instance.forward.Close()
	}
}

func (m *taskProxyManager) RouteStatus(ctx context.Context, taskID int64) TaskProxyRoute {
	upstream, tunnelID, err := m.resolve(ctx, taskID)
	status := TaskProxyRoute{Mode: "direct", TunnelID: tunnelID}
	if err != nil {
		status.Mode, status.Error = "blocked", err.Error()
		return status
	}
	if upstream != "" {
		status.Mode = "global"
		if tunnelID > 0 {
			status.Mode = "tunnel"
		}
		status.Address = proxyDisplayAddress(upstream)
	}
	return status
}

func (m *taskProxyManager) Refresh(taskID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if instance := m.instances[taskID]; instance != nil {
		instance.forward.resetConnections()
	}
}

func (m *taskProxyManager) ResetCapture() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, instance := range m.instances {
		if instance.capture != nil {
			_ = instance.capture.Close()
			instance.capture = nil
		}
	}
}

func (m *taskProxyManager) CloseTask(taskID int64) {
	m.mu.Lock()
	instance := m.instances[taskID]
	delete(m.instances, taskID)
	m.mu.Unlock()
	if instance != nil {
		_ = instance.forward.Close()
		if instance.capture != nil {
			_ = instance.capture.Close()
		}
	}
}

func (m *taskProxyManager) Close() {
	m.mu.Lock()
	m.closed = true
	instances := m.instances
	m.instances = make(map[int64]*taskProxyInstance)
	m.mu.Unlock()
	for _, instance := range instances {
		_ = instance.forward.Close()
		if instance.capture != nil {
			_ = instance.capture.Close()
		}
	}
}

// initTaskProxy requires only the authoritative DB and existing recorder. It
// creates no listener until a task actually needs a target tool.
func (m *Manager) initTaskProxy() {
	if m.pg == nil {
		return
	}
	m.taskProxy = newTaskProxyManager(m.dir, db.NewTunnelStore(m.pg), m.EffectiveProxy, func() *traffic.Traffic { return m.traffic })
}

func (m *Manager) TaskProxyForTaskChecked(ctx context.Context, taskID int64) (string, string, error) {
	if m.pg == nil {
		if m.taskProxy == nil {
			return "", "", errors.New("任务代理服务不可用，已阻止回落全局出口")
		}
		return m.taskProxy.ForTask(ctx, taskID, m.TrafficEnabled())
	}
	policy, err := m.pg.TaskExecutionPolicy(ctx, taskID)
	if err != nil {
		return "", "", errors.New("task exposure policy unavailable; direct fallback is blocked")
	}
	// Only an explicit task-level direct choice bypasses the task proxy chain.
	// An inherited global exposure policy of "direct" still has to honor a
	// process-local proxy-pool overlay selected by the operator.
	if policy.ExposureMode == "direct" {
		return "", "", nil
	}
	if m.taskProxy == nil {
		return "", "", errors.New("任务代理服务不可用，已阻止回落全局出口")
	}
	if policy.EffectiveExposureMode == "require_proxy" {
		route := m.taskProxy.RouteStatus(ctx, taskID)
		if route.Mode == "direct" || route.Mode == "blocked" {
			return "", "", errors.New("this task requires a working proxy; direct execution is blocked")
		}
	}
	address, certificate, err := m.taskProxy.ForTask(ctx, taskID, m.TrafficEnabled())
	if policy.EffectiveExposureMode == "require_proxy" && (err != nil || address == "") {
		return "", "", errors.New("this task requires a working proxy; direct execution is blocked")
	}
	return address, certificate, err
}

func (m *Manager) TaskProxyRouteStatus(ctx context.Context, taskID int64) TaskProxyRoute {
	if m.pg == nil {
		if m.taskProxy == nil {
			return TaskProxyRoute{Mode: "blocked", Error: "任务代理服务不可用"}
		}
		status := m.taskProxy.RouteStatus(ctx, taskID)
		status.Capture = m.TrafficEnabled()
		return status
	}
	policy, err := m.pg.TaskExecutionPolicy(ctx, taskID)
	if err != nil {
		return TaskProxyRoute{Mode: "blocked", Error: "task exposure policy unavailable"}
	}
	capture := m.TrafficEnabled()
	if policy.ExposureMode == "direct" {
		return TaskProxyRoute{Mode: "direct", ExposureMode: policy.EffectiveExposureMode, Capture: capture}
	}
	if m.taskProxy == nil {
		return TaskProxyRoute{Mode: "blocked", ExposureMode: policy.EffectiveExposureMode, Error: "任务代理服务不可用", Capture: capture}
	}
	status := m.taskProxy.RouteStatus(ctx, taskID)
	status.Capture = capture
	status.ExposureMode = policy.EffectiveExposureMode
	if policy.EffectiveExposureMode == "require_proxy" && status.Mode == "direct" {
		return TaskProxyRoute{Mode: "blocked", ExposureMode: policy.EffectiveExposureMode, Error: "this task requires a working proxy", Capture: capture}
	}
	return status
}

func (m *Manager) RefreshTaskProxy(taskID int64) {
	if m.taskProxy != nil {
		m.taskProxy.Refresh(taskID)
	}
}
func (m *Manager) CloseTaskProxy(taskID int64) {
	if m.taskProxy != nil {
		m.taskProxy.CloseTask(taskID)
	}
}
func (m *Manager) closeTaskProxies() {
	if m.taskProxy != nil {
		m.taskProxy.Close()
	}
}
func (m *Manager) resetTaskProxyCapture() {
	if m.taskProxy != nil {
		m.taskProxy.ResetCapture()
	}
}
