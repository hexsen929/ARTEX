package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/db"
)

// Eval is optional in the session driver contract. Keeping the authorization
// wrapper here ensures a PHP evaluation cannot bypass the checks used by Exec,
// including a handoff or target pin revoked after the handle was acquired.
type sessionEvaluator interface {
	Eval(context.Context, string, time.Duration) (string, error)
}

func (s *targetCheckedSession) Eval(ctx context.Context, code string, timeout time.Duration) (string, error) {
	ctx, err := s.authorize(ctx)
	if err != nil {
		return "", err
	}
	evaluator, ok := s.Session.(sessionEvaluator)
	if !ok {
		return "", fmt.Errorf("raw eval requires a plaintext PHP eval session")
	}
	return evaluator.Eval(ctx, code, timeout)
}

func decodeExpertSessionInput(raw json.RawMessage, target any) error {
	if len(raw) == 0 || len(raw) > 256<<10 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return errors.New("invalid session tool input")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("invalid session tool input")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("session tool input must contain one JSON object")
	}
	return nil
}

func (s *Server) expertSessionTools() []actool.CoreTool {
	if s.sessStore == nil || s.sessReg == nil {
		return nil
	}
	return []actool.CoreTool{s.expertListSessionsTool(), s.expertSessionEvalTool()}
}

func (s *Server) expertListSessionsTool() actool.CoreTool {
	schema := objSchema(map[string]any{
		"status": map[string]any{"type": "string", "enum": []string{"alive", "dead"}, "description": "Optional state filter; defaults to alive"},
	})
	schema["additionalProperties"] = false
	return roTool("list_sessions", "List this running task's managed sessions, including explicit handoffs. Returns metadata only, never connection passwords, keys or reusable URLs. The task comes from the trusted running context, not tool input.", schema, func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
		var input struct {
			Status string `json:"status"`
		}
		if err := decodeExpertSessionInput(raw, &input); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		if input.Status == "" {
			input.Status = db.SessionAlive
		}
		if input.Status != db.SessionAlive && input.Status != db.SessionDead {
			return actool.Errorf("status must be alive or dead"), nil
		}
		taskID, done, err := s.beginExpertToolTask(ctx)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		defer done()
		rows, err := s.sessStore.ListForTask(ctx, taskID, input.Status)
		if err != nil {
			return actool.Errorf("Could not read this task's session inventory"), nil
		}
		items := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			item := sessionProjection(row)
			_, live := s.sessReg.Get(row.ID)
			item["available_in_runtime"] = live && row.Status == db.SessionAlive
			items = append(items, item)
		}
		return jsonResult(map[string]any{"sessions": items, "count": len(items), "task_id": taskID})
	})
}

func (s *Server) expertSessionEvalTool() actool.CoreTool {
	schema := objSchema(map[string]any{
		"session_id": map[string]any{"type": "integer", "minimum": 1, "description": "ID of a managed session available to this task"},
		"code":       strParam("PHP code, without opening or closing PHP tags; at most 128 KiB"),
		"timeout":    map[string]any{"type": "integer", "minimum": 1, "maximum": 120, "description": "Timeout in seconds, default 15"},
	}, "session_id", "code")
	schema["additionalProperties"] = false
	return wrTool("session_eval", "Evaluate PHP code through an existing plaintext PHP eval session when shell commands are unavailable. Requires this task's owned or explicitly handed-off session and its current target approval. Other session types return an unsupported error. Output is limited to 64 KiB.", schema, func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
		var input struct {
			SessionID int64  `json:"session_id"`
			Code      string `json:"code"`
			Timeout   int    `json:"timeout"`
		}
		if err := decodeExpertSessionInput(raw, &input); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		if input.SessionID <= 0 || strings.TrimSpace(input.Code) == "" || len(input.Code) > 128<<10 || input.Timeout < 0 || input.Timeout > 120 {
			return actool.Errorf("session_id, code or timeout is invalid"), nil
		}
		_, done, err := s.beginExpertToolTask(ctx)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		defer done()
		resourceDone, err := s.beginIntranetSessionOperation(ctx, input.SessionID)
		if err != nil {
			return actool.Errorf("Session is being archived or removed"), nil
		}
		defer resourceDone()
		handle, err := s.lookupTaskSession(ctx, input.SessionID)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		evaluator, ok := handle.(sessionEvaluator)
		if !ok {
			return actool.Errorf("raw eval requires a plaintext PHP eval session"), nil
		}
		if input.Timeout == 0 {
			input.Timeout = 15
		}
		output, err := evaluator.Eval(ctx, input.Code, time.Duration(input.Timeout)*time.Second)
		if err != nil {
			return actool.Errorf("PHP evaluation failed: " + err.Error()), nil
		}
		s.sessStore.Touch(ctx, input.SessionID)
		return jsonResult(map[string]any{"stdout": truncateOutput(output), "truncated": len(output) > maxSessionToolOutput})
	})
}
