package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/session"
)

// registerFootholdRoutes exposes the operator-facing lifecycle surface for the
// managed session/tunnel/stage modules. Secrets are deliberately omitted from
// all projections; command and file operations pass through the same deletion
// barrier as task-owned operations.
func (s *Server) registerFootholdRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sessions", s.footholdListSessions)
	mux.HandleFunc("GET /api/sessions/{id}", s.footholdGetSession)
	mux.HandleFunc("POST /api/sessions/{id}/probe", s.footholdProbeSession)
	mux.HandleFunc("POST /api/sessions/{id}/exec", s.footholdExecSession)
	mux.HandleFunc("POST /api/sessions/{id}/read", s.footholdReadSession)
	mux.HandleFunc("POST /api/sessions/{id}/write", s.footholdWriteSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", s.footholdDeleteSession)
	mux.HandleFunc("GET /api/sessions/{id}/handoff", s.footholdSessionHandoffs)
	mux.HandleFunc("POST /api/sessions/{id}/handoff", s.footholdHandoffSession)
	mux.HandleFunc("DELETE /api/sessions/{id}/handoff/{task}", s.footholdRevokeHandoff)
	mux.HandleFunc("GET /api/tunnels", s.footholdListTunnels)
	mux.HandleFunc("POST /api/tunnels/{id}/teardown", s.footholdTeardownTunnel)
	mux.HandleFunc("GET /api/intranet/topology", s.intranetWorkspaceTopology)
	mux.HandleFunc("GET /api/intranet/credentials", s.intranetWorkspaceCredentials)
	mux.HandleFunc("GET /api/intranet/egress", s.intranetTaskEgress)
	mux.HandleFunc("POST /api/intranet/egress", s.intranetTaskEgress)
	mux.HandleFunc("GET /api/stage", s.stageList)
	mux.HandleFunc("POST /api/stage", s.stageCreate)
	mux.HandleFunc("DELETE /api/stage/{token}", s.stageDelete)
}

func footholdID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("id 必须为正整数")
	}
	return id, nil
}

func sessionProjection(r *db.SessionRecord) map[string]any {
	if r == nil {
		return nil
	}
	return map[string]any{
		"id": r.ID, "kind": r.Kind, "host_asset_id": r.HostAssetID, "url": sessionPublicAddress(r.URL),
		"lang": r.Lang, "status": r.Status, "created_by_task": r.CreatedByTask,
		"created_by_intent": r.CreatedByIntent, "last_beat": r.LastBeat.Format(time.RFC3339),
		"created_at": r.CreatedAt.Format(time.RFC3339),
	}
}

// Session endpoints may carry credentials in userinfo, path or query. The
// browser only needs the origin to identify the host; never return the reusable
// webshell URL from the management API.
func sessionPublicAddress(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

func (s *Server) footholdListSessions(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil {
		writeErr(w, http.StatusServiceUnavailable, "session service disabled")
		return
	}
	var recs []*db.SessionRecord
	var err error
	taskID, scopeErr := s.intranetWorkspaceScope(r, false)
	if scopeErr != nil {
		writeIntranetScopeError(w, scopeErr)
		return
	}
	if taskID > 0 {
		recs, err = s.sessStore.ListForTask(r.Context(), taskID, r.URL.Query().Get("status"))
	} else {
		recs, err = s.sessStore.List(r.Context(), r.URL.Query().Get("status"))
	}
	if err != nil {
		writeErr(w, 500, "读取会话台账失败")
		return
	}
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		out = append(out, sessionProjection(rec))
	}
	writeJSON(w, 200, map[string]any{"sessions": out, "count": len(out)})
}

func (s *Server) footholdGetSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rec, err := s.sessStore.Get(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "读取会话失败")
		return
	}
	if rec == nil {
		writeErr(w, 404, "会话不存在")
		return
	}
	if err := s.intranetSessionScope(r, id); err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	writeJSON(w, 200, sessionProjection(rec))
}

func (s *Server) footholdSession(r *http.Request) (int64, session.Session, func(), error) {
	id, err := footholdID(r)
	if err != nil {
		return 0, nil, nil, err
	}
	if err := s.intranetSessionScope(r, id); err != nil {
		return 0, nil, nil, err
	}
	done, err := s.beginIntranetSessionOperation(r.Context(), id)
	if err != nil {
		return 0, nil, nil, err
	}
	sess, ok := s.sessReg.Get(id)
	if !ok {
		done()
		return 0, nil, nil, fmt.Errorf("会话不在注册表中")
	}
	return id, &targetCheckedSession{Session: sess, prepare: func(ctx context.Context) (context.Context, error) {
		request := r.WithContext(ctx)
		if err := s.intranetSessionScope(request, id); err != nil {
			return nil, err
		}
		rec, err := s.sessStore.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		if rec == nil {
			return nil, fmt.Errorf("会话已不存在")
		}
		taskID, _, err := parseIntranetScope(request, false)
		if err != nil {
			return nil, err
		}
		if taskID == 0 {
			taskID = rec.CreatedByTask
		}
		ctx, err = s.sessionTargetContext(ctx, taskID, 0)
		if err != nil {
			return nil, err
		}
		if _, err = s.sessionRoECheck(ctx, rec.URL); err != nil {
			return nil, err
		}
		return ctx, nil
	}}, done, nil
}

func (s *Server) footholdProbeSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil || s.sessReg == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, sess, done, err := s.footholdSession(r)
	if err != nil {
		if _, scoped := err.(*intranetScopeError); scoped {
			writeIntranetScopeError(w, err)
		} else {
			writeErr(w, 404, err.Error())
		}
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := sess.Test(ctx); err != nil {
		if sessionAuthorizationFailed(err) {
			writeErr(w, 403, err.Error())
			return
		}
		_ = s.sessStore.UpdateStatus(context.Background(), id, db.SessionDead)
		writeErr(w, 502, err.Error())
		return
	}
	_ = s.sessStore.UpdateStatus(r.Context(), id, db.SessionAlive)
	s.sessStore.Touch(r.Context(), id)
	writeJSON(w, 200, map[string]any{"id": id, "status": db.SessionAlive})
}

func (s *Server) footholdExecSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil || s.sessReg == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, sess, done, err := s.footholdSession(r)
	if err != nil {
		if _, scoped := err.(*intranetScopeError); scoped {
			writeIntranetScopeError(w, err)
		} else {
			writeErr(w, 404, err.Error())
		}
		return
	}
	defer done()
	var req struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := decode(w, r, &req); err != nil || strings.TrimSpace(req.Command) == "" {
		writeErr(w, 400, "command 为必填参数")
		return
	}
	timeout := time.Duration(req.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if timeout > 300*time.Second {
		timeout = 300 * time.Second
	}
	stdout, stderr, err := sess.Exec(r.Context(), req.Command, timeout)
	s.sessStore.Touch(r.Context(), id)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	if len(stdout) > 64<<10 {
		stdout = stdout[:64<<10]
	}
	if len(stderr) > 64<<10 {
		stderr = stderr[:64<<10]
	}
	writeJSON(w, 200, map[string]any{"id": id, "stdout": stdout, "stderr": stderr})
}

func (s *Server) footholdReadSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil || s.sessReg == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, sess, done, err := s.footholdSession(r)
	if err != nil {
		if _, scoped := err.(*intranetScopeError); scoped {
			writeIntranetScopeError(w, err)
		} else {
			writeErr(w, 404, err.Error())
		}
		return
	}
	defer done()
	var req struct {
		Path string `json:"path"`
	}
	if err := decode(w, r, &req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeErr(w, 400, "path 为必填参数")
		return
	}
	data, err := sess.ReadFile(r.Context(), req.Path)
	s.sessStore.Touch(r.Context(), id)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	truncated := false
	if len(data) > 64<<10 {
		data = data[:64<<10]
		truncated = true
	}
	writeJSON(w, 200, map[string]any{"id": id, "path": req.Path, "content": string(data), "content_base64": base64.StdEncoding.EncodeToString(data), "truncated": truncated})
}

func (s *Server) footholdWriteSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil || s.sessReg == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, sess, done, err := s.footholdSession(r)
	if err != nil {
		if _, scoped := err.(*intranetScopeError); scoped {
			writeIntranetScopeError(w, err)
		} else {
			writeErr(w, 404, err.Error())
		}
		return
	}
	defer done()
	var req struct {
		Path          string `json:"path"`
		ContentBase64 string `json:"content_base64"`
	}
	if err := decode(w, r, &req); err != nil || strings.TrimSpace(req.Path) == "" {
		writeErr(w, 400, "path 与 content_base64 为必填参数")
		return
	}
	data, err := base64.StdEncoding.DecodeString(req.ContentBase64)
	if err != nil {
		writeErr(w, 400, "content_base64 解码失败")
		return
	}
	if err := sess.WriteFile(r.Context(), req.Path, data); err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	s.sessStore.Touch(r.Context(), id)
	writeJSON(w, 200, map[string]any{"id": id, "bytes": len(data)})
}

func (s *Server) footholdDeleteSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil || s.sessReg == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.intranetSessionScope(r, id); err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	done, err := s.beginIntranetSessionOperation(r.Context(), id)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	defer done()
	s.sessReg.Remove(id)
	if err := s.sessStore.UpdateStatus(r.Context(), id, db.SessionDead); err != nil {
		writeErr(w, 500, "更新会话状态失败")
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "status": db.SessionDead})
}

func (s *Server) footholdListTunnels(w http.ResponseWriter, r *http.Request) {
	if s.tunnels == nil {
		writeJSON(w, 200, map[string]any{"tunnels": []any{}, "count": 0})
		return
	}
	var recs []*db.TunnelRecord
	var err error
	taskID, scopeErr := s.intranetWorkspaceScope(r, false)
	if scopeErr != nil {
		writeIntranetScopeError(w, scopeErr)
		return
	}
	if taskID > 0 {
		recs, err = s.tunnels.TaskRecords(r.Context(), taskID)
	} else {
		recs, err = s.tunnels.ActiveRecords(r.Context())
	}
	if err != nil {
		writeErr(w, 500, "读取隧道台账失败")
		return
	}
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		out = append(out, tunnelProjection(rec))
	}
	writeJSON(w, 200, map[string]any{"tunnels": out, "count": len(out)})
}

func (s *Server) footholdTeardownTunnel(w http.ResponseWriter, r *http.Request) {
	if s.tunnels == nil {
		writeErr(w, 503, "tunnel service disabled")
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rec, err := s.intranetTunnelScope(r, id)
	if err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	done, err := s.beginIntranetTaskOperation(rec.TaskID)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	defer done()
	if err := s.tunnels.Teardown(r.Context(), id); err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "state": db.TunnelStopped})
}
