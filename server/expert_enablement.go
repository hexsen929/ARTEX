package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/hexsen929/openai/agent"
)

type expertEnabledTemplateItem struct {
	expertTemplateItem
	Installed  bool `json:"installed"`
	Enabled    bool `json:"enabled"`
	Manageable bool `json:"manageable"`
}

func expertTemplateByKey(key string) (expertTemplate, bool) {
	var definitions []expertTemplate
	if json.Unmarshal(expertDefinitions, &definitions) != nil {
		return expertTemplate{}, false
	}
	for _, definition := range definitions {
		if definition.Key == key {
			return definition, true
		}
	}
	return expertTemplate{}, false
}

// Only the extension's seven custom roles are gated. A same-name built-in and
// every other base/custom role retain their native behavior.
func (s *Server) expertRoleAvailable(key string) bool {
	if _, ok := expertTemplateByKey(key); !ok {
		return true
	}
	if s == nil || s.m == nil || s.m.pg == nil {
		return false
	}
	role, err := s.m.pg.GetAgentByKey(key)
	return err == nil && role != nil && (role.Builtin || role.Enabled)
}

func (s *Server) expertConversationIDs(ctx context.Context, keys []string) ([]int64, error) {
	rows, err := s.m.pg.QueryContext(ctx, `SELECT id FROM conversations WHERE agent_key=ANY($1::text[])`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Read after the disable commit: any run that could have passed the old flag
// must already have a committed conversation. A later start sees disabled at
// its execution guard. Retry independently of a disconnected HTTP requester.
func (s *Server) finishExpertRoleDisable(ctx context.Context, keys []string) error {
	ids, err := s.expertConversationIDs(ctx, keys)
	if err != nil {
		retry, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		ids, err = s.expertConversationIDs(retry, keys)
	}
	s.stopExpertRoleRuns(keys, ids)
	return err
}

// The persisted enabled flag is committed before cancelling runs. Execution
// entrypoints recheck it after registering cancellation, closing the start race.
func (s *Server) stopExpertRoleRuns(keys []string, conversationIDs []int64) {
	s.queueMu.Lock()
	for _, key := range keys {
		delete(s.triggerQ, key)
		if s.triggerActive[key] == 0 {
			delete(s.triggerCfg, key)
		}
	}
	s.queueMu.Unlock()
	s.chatMu.Lock()
	var cancels []context.CancelCauseFunc
	for _, id := range conversationIDs {
		if cancel := s.chatCancel[s.convBusyKey(id)]; cancel != nil {
			cancels = append(cancels, cancel)
		}
	}
	s.chatMu.Unlock()
	for _, cancel := range cancels {
		cancel(agent.Causef("expert_role_disabled", "The expert role was disabled", "The user disabled this expert role; its conversation turn was stopped"))
	}
}

// A single UPDATE makes bulk disable atomic and idempotent. Configuration,
// prompts, bindings, triggers and history are deliberately retained.
func (s *Server) disableExpertTemplates(w http.ResponseWriter, r *http.Request) {
	var definitions []expertTemplate
	if err := json.Unmarshal(expertDefinitions, &definitions); err != nil {
		writeErr(w, 503, "Could not read expert templates")
		return
	}
	keys := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		keys = append(keys, definition.Key)
	}
	tx, err := s.m.pg.BeginTx(r.Context(), nil)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer tx.Rollback()
	// Share the install lock so a concurrent install cannot be half-observed.
	if _, err = tx.ExecContext(r.Context(), `SELECT pg_advisory_xact_lock(7337741058)`); err != nil {
		extensionError(w, err)
		return
	}
	rows, err := tx.QueryContext(r.Context(), `UPDATE agents SET enabled=false WHERE key=ANY($1::text[]) AND NOT builtin RETURNING key`, keys)
	if err != nil {
		extensionError(w, err)
		return
	}
	disabled := []string{}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			break
		}
		disabled = append(disabled, key)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		extensionError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	if err := s.finishExpertRoleDisable(r.Context(), disabled); err != nil {
		writeJSON(w, 500, map[string]any{"error": "Expert roles disabled, but stopping active conversations could not be confirmed", "enabled": false, "disabled": disabled})
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": false, "disabled": disabled, "disabled_count": len(disabled)})
}

func (s *Server) setExpertTemplateEnabled(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	definition, ok := expertTemplateByKey(key)
	if !ok {
		writeErr(w, 404, "Unknown expert template")
		return
	}
	var input struct {
		Enabled *bool `json:"enabled"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		writeErr(w, 400, "enabled is required")
		return
	}
	tx, err := s.m.pg.BeginTx(r.Context(), nil)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(r.Context(), `SELECT pg_advisory_xact_lock(7337741058)`); err != nil {
		extensionError(w, err)
		return
	}
	var builtin, currentEnabled bool
	if err = tx.QueryRowContext(r.Context(), `SELECT builtin,enabled FROM agents WHERE key=$1 FOR UPDATE`, key).Scan(&builtin, &currentEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, 404, "Expert role is not installed")
		} else {
			extensionError(w, err)
		}
		return
	}
	if builtin {
		writeErr(w, 409, "Built-in roles cannot be changed by expert templates")
		return
	}
	var dependencies *expertDependencies
	if *input.Enabled {
		status, err := s.expertTemplateStatus(definition, true)
		if err != nil {
			extensionError(w, err)
			return
		}
		dependencies = &status
		if !status.Ready {
			writeJSON(w, 409, map[string]any{"error": "Required dependencies unavailable", "enabled": currentEnabled, "dependencies": status})
			return
		}
	}
	if _, err = tx.ExecContext(r.Context(), `UPDATE agents SET enabled=$2 WHERE key=$1 AND NOT builtin`, key, *input.Enabled); err != nil {
		extensionError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	if !*input.Enabled {
		if err := s.finishExpertRoleDisable(r.Context(), []string{key}); err != nil {
			writeJSON(w, 500, map[string]any{"error": "Expert role disabled, but stopping active conversations could not be confirmed", "key": key, "enabled": false})
			return
		}
	}
	writeJSON(w, 200, map[string]any{"key": key, "enabled": *input.Enabled, "dependencies": dependencies})
}
