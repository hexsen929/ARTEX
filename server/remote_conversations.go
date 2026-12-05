package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
	"net/http"
	"slices"
	"strconv"
	"time"
)

type remoteConversation struct {
	ConversationID int64
	TaskID         sql.NullInt64
	AgentKey, Kind string
	ResourceID     int64
	Revision       int64
}

func (s *Server) remoteConversation(ctx context.Context, id int64) (*remoteConversation, error) {
	row := &remoteConversation{}
	err := s.m.pg.QueryRowContext(ctx, `SELECT conversation_id,task_id,agent_key,kind,resource_id,resource_revision FROM remote_conversations WHERE conversation_id=$1`, id).Scan(&row.ConversationID, &row.TaskID, &row.AgentKey, &row.Kind, &row.ResourceID, &row.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return row, err
}
func (s *Server) validateRemoteConversation(ctx context.Context, row *remoteConversation) error {
	role, err := s.m.pg.GetAgentByKey(row.AgentKey)
	if err != nil {
		return err
	}
	if role == nil || !role.Enabled {
		return errors.New("remote role disabled or removed")
	}
	if row.TaskID.Valid {
		var available bool
		if err := s.m.pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks t WHERE id=$1 AND deleted_at IS NULL AND NOT paused AND status NOT IN ('done','failed','timeout') AND NOT EXISTS(SELECT 1 FROM task_archives a WHERE a.task_id=t.id AND a.state!='archive_failed'))`, row.TaskID.Int64).Scan(&available); err != nil {
			return err
		}
		if !available {
			return errors.New("source task is paused, archived, terminal or removed")
		}
		tid := strconv.FormatInt(row.TaskID.Int64, 10)
		task, ok := s.m.Task(tid)
		if !ok || (s.engine != nil && s.engine.IsDeleting(tid)) {
			return errors.New("source task unavailable")
		}
		lifecycle := task.lifecycleSnapshot()
		if lifecycle.Paused || isTerminalStatus(lifecycle.Status) {
			return errors.New("source task is paused or terminal")
		}
		tx, err := s.m.pg.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = db.LockTaskEvidenceTx(tx, row.TaskID.Int64); err != nil {
			return err
		}
	}
	var usable bool
	switch row.Kind {
	case "c2":
		if err := s.m.pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM c2_sessions WHERE id=$1 AND status='active')`, row.ResourceID).Scan(&usable); err != nil {
			return err
		}
	case "vps":
		if err := s.m.pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM vps_hosts WHERE id=$1 AND enabled AND kind='ssh' AND ($2::bigint=0 OR version=$2))`, row.ResourceID, row.Revision).Scan(&usable); err != nil {
			return err
		}
	default:
		return errors.New("unknown remote resource kind")
	}
	if !usable {
		return errors.New("bound remote resource unavailable")
	}
	return nil
}
func (s *Server) prepareRemoteConversationTurn(ctx context.Context, c *db.Conversation) (context.Context, func(), error) {
	row, err := s.remoteConversation(ctx, c.ID)
	if err != nil || row == nil {
		return ctx, func() {}, err
	}
	if c.AgentKey != row.AgentKey {
		return ctx, func() {}, errors.New("remote role binding changed")
	}
	if err = s.validateRemoteConversation(ctx, row); err != nil {
		return ctx, func() {}, err
	}
	child, cancel := context.WithCancel(intercept.WithConvID(ctx, c.ID))
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-ticker.C:
				if s.validateRemoteConversation(child, row) != nil {
					cancel()
					return
				}
			}
		}
	}()
	tools := s.remoteConversationTools(row)
	if row.TaskID.Valid {
		child = intercept.WithTaskContext(child, strconv.FormatInt(row.TaskID.Int64, 10), row.AgentKey, nil)
	}
	return agent.WithChatToolSubset(child, tools), cancel, nil
}
func (s *Server) remoteConversationTools(row *remoteConversation) []actool.CoreTool {
	valid := func(ctx context.Context, key string) error {
		if err := s.validateRemoteConversation(ctx, row); err != nil {
			return err
		}
		tool, err := s.m.pg.GetTool(key)
		if err != nil {
			return err
		}
		if tool == nil || !tool.Enabled || !slices.Contains(tool.Agents, row.AgentKey) {
			return errors.New("remote tool binding revoked")
		}
		return nil
	}
	if row.Kind == "c2" {
		execute := wrTool("c2_exec", "Queue a command only on the explicitly bound C2 session. Uses native approval for each remote operation.", objSchema(map[string]any{"command": strParam("Command for the bound session")}, "command"), func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			if err := valid(ctx, "c2_exec"); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var input struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(raw, &input) != nil {
				return actool.Errorf("invalid command"), nil
			}
			ctx = context.WithValue(ctx, remoteBindingContextKey{}, row)
			payload, _ := json.Marshal(map[string]any{"type": "shell", "command": input.Command})
			id, _, err := s.queueOperatorC2Task(ctx, row.ResourceID, payload, "ai")
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}

			status, err := s.awaitOperatorC2Approval(ctx, id, row.ResourceID, "shell", payload)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{"id": id, "status": status})
		})
		result := roTool("c2_task_result", "Read results only from the explicitly bound C2 session.", objSchema(map[string]any{"task_id": reviewIDParam("Optional C2 operation ID")}), func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			if err := valid(ctx, "c2_task_result"); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			var input struct {
				ID int64 `json:"task_id"`
			}
			if json.Unmarshal(raw, &input) != nil {
				return actool.Errorf("invalid operation ID"), nil
			}
			items, err := s.operatorSQLList(ctx, `SELECT jsonb_build_object('id',id,'task_type',task_type,'status',status,'result_text',left(result_text,65536),'error',left(error,4000)) FROM c2_tasks t WHERE session_id=$1 AND ($2::bigint=0 OR id=$2) ORDER BY id DESC LIMIT 20`, row.ResourceID, input.ID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(items)
		})
		return []actool.CoreTool{execute, result}
	}
	execute := wrTool("vps_exec", "Execute on the explicitly bound registered VPS. Destination and credentials come from the native encrypted host store.", objSchema(map[string]any{"command": strParam("Command for the registered VPS")}, "command"), func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
		if err := valid(ctx, "vps_exec"); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		var input struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(raw, &input) != nil || input.Command == "" || len(input.Command) > 32<<10 {
			return actool.Errorf("invalid command"), nil
		}
		if s.m.interceptor == nil || !s.m.interceptor.HandleAsk(ctx, row.ConversationID, intercept.Decision{Action: "ask", Message: "Execute command on the bound registered VPS", TimeoutEnabled: true, TimeoutSeconds: 300, TimeoutAction: "deny"}, "vps_exec", raw) {
			return actool.Errorf("VPS operation not approved"), nil
		}
		if err := valid(ctx, "vps_exec"); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		out, err := s.runVPSCommand(ctx, row.ResourceID, input.Command)
		if err != nil && out == nil {
			return actool.Errorf(err.Error()), nil
		}
		return jsonResult(out)
	})
	return []actool.CoreTool{execute}
}
func (s *Server) createRemoteConversation(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "c2" && kind != "vps" {
		writeErr(w, 400, "Unknown remote resource kind")
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var input struct {
		AgentKey  string `json:"agent_key"`
		TaskID    int64  `json:"task_id"`
		ProfileID *int64 `json:"llm_profile_id"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	if input.AgentKey == "" {
		input.AgentKey = "pentest"
	}
	role, err := s.m.pg.GetAgentByKey(input.AgentKey)
	if err != nil || role == nil || !role.Enabled {
		writeErr(w, 400, "Enabled role required")
		return
	}
	row := &remoteConversation{AgentKey: input.AgentKey, Kind: kind, ResourceID: id}
	if input.TaskID > 0 {
		row.TaskID = sql.NullInt64{Int64: input.TaskID, Valid: true}
	}
	if kind == "vps" {
		if err = s.m.pg.QueryRowContext(r.Context(), `SELECT version FROM vps_hosts WHERE id=$1`, id).Scan(&row.Revision); err != nil {
			extensionError(w, err)
			return
		}
	}
	if err = s.validateRemoteConversation(r.Context(), row); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	tx, err := s.m.pg.BeginTx(r.Context(), nil)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer tx.Rollback()
	if row.TaskID.Valid {
		if err = db.LockTaskEvidenceTx(tx, row.TaskID.Int64); err != nil {
			extensionError(w, err)
			return
		}
	}
	if err = tx.QueryRow(`INSERT INTO conversations(agent_key,title,llm_profile_id)VALUES($1,$2,$3)RETURNING id`, row.AgentKey, fmt.Sprintf("%s resource #%d", kind, id), input.ProfileID).Scan(&row.ConversationID); err != nil {
		extensionError(w, err)
		return
	}
	var owner any
	if row.TaskID.Valid {
		owner = row.TaskID.Int64
	}
	if _, err = tx.Exec(`INSERT INTO remote_conversations(conversation_id,task_id,agent_key,kind,resource_id,resource_revision)VALUES($1,$2,$3,$4,$5,$6)`, row.ConversationID, owner, row.AgentKey, kind, id, row.Revision); err != nil {
		extensionError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"conversation_id": row.ConversationID})
}
func (s *Server) seedRemoteConversationTools() {
	// Default-bind only the dedicated remote tools; existing operator bindings
	// remain untouched. Runtime calls additionally require the explicit resource.
	for _, kind := range []string{"c2", "vps"} {
		for _, tool := range s.remoteConversationTools(&remoteConversation{Kind: kind}) {
			schema, _ := json.Marshal(tool.InputSchema())
			_ = s.m.pg.SeedTool(tool.Name(), tool.Description(), schema, json.RawMessage(`["pentest"]`))
		}
	}
}

type remoteBindingContextKey struct{}
