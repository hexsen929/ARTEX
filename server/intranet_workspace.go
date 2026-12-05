package server

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/tunnel"
)

// Workspace requests carry an explicit task. The optional company is an
// additional filter, not authority to operate on a different task's resource.
type intranetScopeError struct {
	status  int
	message string
}

func (e *intranetScopeError) Error() string { return e.message }

func writeIntranetScopeError(w http.ResponseWriter, err error) {
	if scoped, ok := err.(*intranetScopeError); ok {
		writeErr(w, scoped.status, scoped.message)
		return
	}
	writeErr(w, http.StatusInternalServerError, "读取内网任务范围失败")
}

func parseIntranetScope(r *http.Request, required bool) (taskID, companyID int64, err error) {
	q := r.URL.Query()
	parse := func(key string, required bool) (int64, error) {
		raw, present := q[key]
		if !present {
			if required {
				return 0, &intranetScopeError{400, key + " 必须为正整数"}
			}
			return 0, nil
		}
		if len(raw) != 1 {
			return 0, &intranetScopeError{400, key + " 只能填写一次"}
		}
		id, e := strconv.ParseInt(strings.TrimSpace(raw[0]), 10, 64)
		if e != nil || id <= 0 {
			return 0, &intranetScopeError{400, key + " 必须为正整数"}
		}
		return id, nil
	}
	taskID, err = parse("task_id", required)
	if err != nil {
		return
	}
	companyID, err = parse("company_id", false)
	if err == nil && companyID > 0 && taskID == 0 {
		err = &intranetScopeError{400, "company_id 必须与 task_id 一起填写"}
	}
	return
}

func (s *Server) intranetWorkspaceScope(r *http.Request, required bool) (int64, error) {
	taskID, companyID, err := parseIntranetScope(r, required)
	if err != nil || taskID == 0 {
		return taskID, err
	}
	if s.m == nil || s.m.pg == nil {
		return 0, &intranetScopeError{503, "任务数据库未就绪"}
	}
	var exists bool
	err = s.m.pg.QueryRowContext(r.Context(), `SELECT EXISTS(
SELECT 1 FROM tasks t WHERE t.id=$1 AND t.deleted_at IS NULL
AND ($2::bigint=0 OR EXISTS(SELECT 1 FROM task_scope ts
WHERE ts.task_id=t.id AND ts.kind='company' AND ts.company_id=$2)))`, taskID, companyID).Scan(&exists)
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, &intranetScopeError{404, "当前任务或公司范围不可用"}
	}
	return taskID, nil
}

func (s *Server) intranetSessionScope(r *http.Request, sessionID int64) error {
	taskID, err := s.intranetWorkspaceScope(r, false)
	if err != nil {
		return err
	}
	if s.m == nil || s.m.pg == nil {
		return &intranetScopeError{503, "任务数据库未就绪"}
	}
	var allowed bool
	if taskID > 0 {
		err = s.m.pg.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM sessions s
WHERE s.id=$1 AND (s.created_by_task=$2 OR EXISTS(
SELECT 1 FROM task_session_bindings b WHERE b.session_id=s.id AND b.task_id=$2)))`, sessionID, taskID).Scan(&allowed)
	} else {
		// Legacy global API calls remain available, but retained resources whose
		// only owning tasks were deleted cannot be revived by a manual request.
		err = s.m.pg.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM sessions s
WHERE s.id=$1 AND (s.created_by_task IS NULL OR EXISTS(
SELECT 1 FROM tasks t WHERE t.id=s.created_by_task AND t.deleted_at IS NULL) OR EXISTS(
SELECT 1 FROM task_session_bindings b JOIN tasks t ON t.id=b.task_id AND t.deleted_at IS NULL WHERE b.session_id=s.id)))`, sessionID).Scan(&allowed)
	}
	if err != nil {
		return err
	}
	if !allowed {
		return &intranetScopeError{404, "会话不属于当前可用任务范围"}
	}
	return nil
}

func (s *Server) intranetTunnelScope(r *http.Request, tunnelID int64) (*db.TunnelRecord, error) {
	taskID, err := s.intranetWorkspaceScope(r, false)
	if err != nil {
		return nil, err
	}
	if s.m == nil || s.m.pg == nil {
		return nil, &intranetScopeError{503, "任务数据库未就绪"}
	}
	rec, err := db.NewTunnelStore(s.m.pg).Get(r.Context(), tunnelID)
	if err != nil {
		return nil, err
	}
	if rec == nil || (taskID > 0 && rec.TaskID != taskID) {
		return nil, &intranetScopeError{404, "隧道不属于当前任务范围"}
	}
	var live bool
	if err = s.m.pg.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND deleted_at IS NULL)`, rec.TaskID).Scan(&live); err != nil {
		return nil, err
	}
	if !live {
		return nil, &intranetScopeError{404, "隧道所属任务已删除或归档"}
	}
	return rec, nil
}

func tunnelProjection(rec *db.TunnelRecord) map[string]any {
	// deploy_params contains generated tunnel authentication. It must never be
	// sent to the browser merely to display a lifecycle row.
	var plan tunnel.Plan
	_ = json.Unmarshal(rec.DeployParams, &plan)
	proxyAddress := ""
	if rec.Kind == tunnel.KindSocks && plan.SocksPort > 0 && plan.SocksPort <= 65535 {
		proxyAddress = "socks5://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(plan.SocksPort))
	}
	lastError := rec.Error
	if plan.AuthPass != "" {
		lastError = strings.ReplaceAll(lastError, plan.AuthPass, "[redacted]")
	}
	return map[string]any{
		"proxy_address": proxyAddress, "credentials_required": rec.Adapter == tunnel.AdapterSuo5 && (plan.AuthUser != "" || plan.AuthPass != ""),
		"id": rec.ID, "task_id": rec.TaskID, "kind": rec.Kind, "adapter": rec.Adapter,
		"listen_host": rec.ListenHost, "listen_port": rec.ListenPort,
		"target_host": rec.TargetHost, "target_port": rec.TargetPort,
		"via_session_id": rec.ViaSessionID, "state": rec.State,
		"last_check": rec.LastCheck, "error": lastError, "created_at": rec.CreatedAt,
	}
}

type workspaceTopologyNode struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Kind       string  `json:"kind"`
	IP         string  `json:"ip"`
	SessionIDs []int64 `json:"session_ids"`
	Status     string  `json:"status"`
}

type workspaceTopologyEdge struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Kind     string `json:"kind"`
	TunnelID int64  `json:"tunnel_id,omitempty"`
	Status   string `json:"status"`
}

func assembleWorkspaceTopology(sessions []*db.SessionRecord, tunnels []*db.TunnelRecord) ([]workspaceTopologyNode, []workspaceTopologyEdge) {
	nodes := map[string]*workspaceTopologyNode{"platform": {ID: "platform", Label: "OpenAI", Kind: "platform", SessionIDs: []int64{}, Status: "local"}}
	edges := []workspaceTopologyEdge{}
	sessionNodes := map[int64]string{}
	for _, rec := range sessions {
		host := ""
		if u, err := url.Parse(rec.URL); err == nil {
			host = u.Hostname()
		}
		id := "host:" + host
		if rec.HostAssetID > 0 {
			id = fmt.Sprintf("asset:%d", rec.HostAssetID)
		}
		if host == "" {
			id = fmt.Sprintf("session:%d", rec.ID)
		}
		node := nodes[id]
		if node == nil {
			label := host
			if label == "" {
				label = fmt.Sprintf("会话 #%d", rec.ID)
			}
			node = &workspaceTopologyNode{ID: id, Label: label, Kind: "host", IP: host, SessionIDs: []int64{}, Status: rec.Status}
			nodes[id] = node
		}
		node.SessionIDs = append(node.SessionIDs, rec.ID)
		if rec.Status == db.SessionAlive {
			node.Status = db.SessionAlive
		}
		sessionNodes[rec.ID] = id
		edges = append(edges, workspaceTopologyEdge{Source: "platform", Target: id, Kind: "session", Status: rec.Status})
	}
	for _, rec := range tunnels {
		target := sessionNodes[rec.ViaSessionID]
		if target == "" {
			continue
		} // Never infer a hidden session from another task.
		if rec.Kind == "portfwd" && rec.TargetHost != "" {
			id := "target:" + rec.TargetHost + ":" + strconv.Itoa(rec.TargetPort)
			if nodes[id] == nil {
				nodes[id] = &workspaceTopologyNode{ID: id, Label: rec.TargetHost + ":" + strconv.Itoa(rec.TargetPort), Kind: "target", IP: rec.TargetHost, SessionIDs: []int64{}, Status: rec.State}
			}
			edges = append(edges, workspaceTopologyEdge{Source: target, Target: id, Kind: "tunnel", TunnelID: rec.ID, Status: rec.State})
		} else {
			edges = append(edges, workspaceTopologyEdge{Source: "platform", Target: target, Kind: "tunnel", TunnelID: rec.ID, Status: rec.State})
		}
	}
	out := make([]workspaceTopologyNode, 0, len(nodes))
	for _, node := range nodes {
		sort.Slice(node.SessionIDs, func(i, j int) bool { return node.SessionIDs[i] < node.SessionIDs[j] })
		out = append(out, *node)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, edges
}

func (s *Server) intranetWorkspaceTopology(w http.ResponseWriter, r *http.Request) {
	taskID, err := s.intranetWorkspaceScope(r, true)
	if err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	if s.sessStore == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	sessions, err := s.sessStore.ListForTask(r.Context(), taskID, "")
	if err != nil {
		writeErr(w, 500, "读取任务会话失败")
		return
	}
	tunnels, err := db.NewTunnelStore(s.m.pg).ListByTask(r.Context(), taskID)
	if err != nil {
		writeErr(w, 500, "读取任务隧道失败")
		return
	}
	assets, err := s.m.Assets().QueryByTask(taskID, "", 1001, 0)
	if err != nil {
		writeErr(w, 500, "读取任务资产失败")
		return
	}
	truncated := len(assets) > 1000
	if truncated {
		assets = assets[:1000]
	}
	nodes, edges := assembleWorkspaceTopology(sessions, tunnels)
	nodes, edges = mergeObservedAssetTopology(nodes, edges, assets)
	writeJSON(w, 200, map[string]any{"nodes": nodes, "edges": edges, "truncated": truncated})
}

func (s *Server) intranetWorkspaceCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	taskID, err := s.intranetWorkspaceScope(r, true)
	if err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	list, err := s.m.pg.TaskCredentials(taskID)
	if err != nil {
		writeErr(w, 500, "读取任务凭据失败")
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, credential := range list {
		out = append(out, taskCredentialDTO(credential))
	}
	writeJSON(w, 200, map[string]any{"credentials": out})
}
