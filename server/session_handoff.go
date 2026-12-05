package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

func (s *Server) sessionHandoffTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: "session_handoff",
		Description: "显式把当前任务创建的会话移交给存活子任务或直接引用当前任务的任务。" +
			"只新增指定任务的会话使用权限；不会继承目标审批 pins，不移交密码，不允许接收者再次转授。",
		Schema: map[string]any{"type": "object", "properties": map[string]any{
			"session_id": map[string]any{"type": "integer", "description": "当前任务创建的会话 id"},
			"task_id":    map[string]any{"type": "integer", "description": "接收会话的子任务或直接引用任务 id"},
		}, "required": []any{"session_id", "task_id"}},
		ReadOnly: func(json.RawMessage) bool { return false }, Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var a struct {
				SessionID int64 `json:"session_id"`
				TaskID    int64 `json:"task_id"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("移交参数无效"), nil
			}
			owner := agent.RunInfoFrom(ctx).TaskID
			if owner <= 0 || s.sessStore == nil {
				return actool.Errorf("会话移交需要有效创建任务上下文"), nil
			}
			done, err := s.beginSessionHandoff(ctx, a.SessionID, a.TaskID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			defer done()
			if err := s.sessStore.BindTaskFromOwner(ctx, a.SessionID, owner, a.TaskID); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			s.recordSessionHandoff(a.SessionID, owner, a.TaskID, "grant")
			return jsonResult(map[string]any{"session_id": a.SessionID, "task_id": a.TaskID, "authorized": true, "target_approval_inherited": false})
		},
	})
}

func (s *Server) beginSessionHandoff(ctx context.Context, sessionID, taskID int64) (func(), error) {
	if sessionID <= 0 || taskID <= 0 {
		return nil, fmt.Errorf("session_id 和 task_id 必须为正整数")
	}
	first, err := s.beginIntranetSessionOperation(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	second, err := s.beginIntranetTaskOperation(taskID)
	if err != nil {
		first()
		return nil, err
	}
	return func() { second(); first() }, nil
}

func (s *Server) footholdSessionHandoffs(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err = s.intranetSessionScope(r, id); err != nil {
		writeIntranetScopeError(w, err)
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
	ids, err := s.sessStore.BoundTaskIDs(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "读取会话授权失败")
		return
	}
	writeJSON(w, 200, map[string]any{"session_id": id, "owner_task_id": rec.CreatedByTask, "task_ids": ids})
}

func (s *Server) footholdHandoffSession(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err = s.intranetSessionScope(r, id); err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	var a struct {
		TaskID int64 `json:"task_id"`
	}
	if err = decode(w, r, &a); err != nil || a.TaskID <= 0 {
		writeErr(w, 400, "task_id 必须为正整数")
		return
	}
	done, err := s.beginSessionHandoff(r.Context(), id, a.TaskID)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	defer done()
	if err = s.sessStore.BindTask(r.Context(), id, a.TaskID); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	rec, _ := s.sessStore.Get(r.Context(), id)
	owner := int64(0)
	if rec != nil {
		owner = rec.CreatedByTask
	}
	s.recordSessionHandoff(id, owner, a.TaskID, "grant")
	writeJSON(w, 200, map[string]any{"session_id": id, "task_id": a.TaskID, "authorized": true, "target_approval_inherited": false})
}

func (s *Server) footholdRevokeHandoff(w http.ResponseWriter, r *http.Request) {
	if s.sessStore == nil {
		writeErr(w, 503, "session service disabled")
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err = s.intranetSessionScope(r, id); err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	taskID, err := strconv.ParseInt(r.PathValue("task"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, 400, "task 必须为正整数")
		return
	}
	done, err := s.beginSessionHandoff(r.Context(), id, taskID)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	defer done()
	removed, err := s.sessStore.UnbindTask(r.Context(), taskID, id)
	if err != nil {
		status := 400
		if errors.Is(err, db.ErrSessionTaskOwner) {
			status = 409
		}
		writeErr(w, status, err.Error())
		return
	}
	rec, _ := s.sessStore.Get(r.Context(), id)
	owner := int64(0)
	if rec != nil {
		owner = rec.CreatedByTask
	}
	if removed {
		s.recordSessionHandoff(id, owner, taskID, "revoke")
	}
	writeJSON(w, 200, map[string]any{"session_id": id, "task_id": taskID, "removed": removed})
}

func (s *Server) recordSessionHandoff(sessionID, ownerTaskID, taskID int64, action string) {
	if s.m == nil {
		return
	}
	detail, _ := json.Marshal(map[string]any{"session_id": sessionID, "owner_task_id": ownerTaskID, "task_id": taskID, "action": action})
	for _, id := range []int64{ownerTaskID, taskID} {
		if id <= 0 || (id == ownerTaskID && ownerTaskID == taskID) {
			continue
		}
		if task, ok := s.m.Task(strconv.FormatInt(id, 10)); ok && task.Store != nil {
			if _, err := task.Store.AppendActivity(db.Activity{Worker: "operator", Kind: "session_handoff", Tool: "session_handoff", Summary: fmt.Sprintf("Session %d %s task %d", sessionID, action, taskID), Detail: string(detail)}); err != nil {
				log.Printf("[session] record handoff: %v", err)
			}
		}
	}
}
