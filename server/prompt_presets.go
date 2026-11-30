package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

type promptPreset struct {
	ID      int64  `json:"id"`
	Version int64  `json:"version"`
	Name    string `json:"name"`
	Body    string `json:"body"`
}

func extensionError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 409, "The record changed or no longer exists")
	} else {
		writeErr(w, 503, "Extension operation failed")
	}
}
func (s *Server) listPromptPresets(w http.ResponseWriter, r *http.Request) {
	rows, err := s.m.pg.QueryContext(r.Context(), `SELECT id,version,name,body FROM prompt_presets ORDER BY id LIMIT 64`)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer rows.Close()
	items := []promptPreset{}
	for rows.Next() {
		var row promptPreset
		if err = rows.Scan(&row.ID, &row.Version, &row.Name, &row.Body); err != nil {
			extensionError(w, err)
			return
		}
		items = append(items, row)
	}
	if err = rows.Err(); err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) savePromptPreset(w http.ResponseWriter, r *http.Request) {
	var input promptPreset
	if !reportDecode(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.Name) == "" || len(input.Name) > 200 || len(input.Body) > 32<<10 || !utf8.ValidString(input.Body) || strings.ContainsRune(input.Body, 0) {
		writeErr(w, 400, "Preset name required; body limit is 32 KiB")
		return
	}
	tx, err := s.m.pg.BeginTx(r.Context(), nil)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(7337741060)`); err != nil {
		extensionError(w, err)
		return
	}
	if r.PathValue("id") == "" {
		if input.ID != 0 || input.Version != 0 {
			writeErr(w, 400, "New presets cannot specify an ID or version")
			return
		}
		var count int
		if err = tx.QueryRow(`SELECT count(*) FROM prompt_presets`).Scan(&count); err != nil {
			extensionError(w, err)
			return
		}
		if count >= 64 {
			writeErr(w, 413, "At most 64 prompt presets are allowed")
			return
		}
		err = tx.QueryRow(`INSERT INTO prompt_presets(name,body) VALUES($1,$2) RETURNING id,version`, input.Name, input.Body).Scan(&input.ID, &input.Version)
	} else {
		id, e := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if e != nil || id < 1 || (input.ID != 0 && input.ID != id) {
			writeErr(w, 400, "Invalid preset ID")
			return
		}
		input.ID = id
		err = tx.QueryRow(`UPDATE prompt_presets SET name=$2,body=$3,version=version+1,updated_at=now() WHERE id=$1 AND version=$4 RETURNING version`, id, input.Name, input.Body, input.Version).Scan(&input.Version)
	}
	if err != nil {
		extensionError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, input)
}
func (s *Server) deletePromptPreset(w http.ResponseWriter, r *http.Request) {
	id, e1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	version, e2 := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if e1 != nil || e2 != nil || id < 1 || version < 1 {
		writeErr(w, 400, "Invalid preset ID or version")
		return
	}
	res, err := s.m.pg.ExecContext(r.Context(), `DELETE FROM prompt_presets WHERE id=$1 AND version=$2`, id, version)
	if err != nil {
		extensionError(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		extensionError(w, sql.ErrNoRows)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}
func (s *Server) applyPromptPreset(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version  int64  `json:"version"`
		AgentKey string `json:"agent_key"`
		PromptID *int64 `json:"expected_prompt_id"`
		Append   bool   `json:"append"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 || input.Version < 1 {
		writeErr(w, 400, "Invalid preset ID or version")
		return
	}
	tx, err := s.m.pg.BeginTx(r.Context(), nil)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer tx.Rollback()
	var body string
	if err = tx.QueryRow(`SELECT body FROM prompt_presets WHERE id=$1 AND version=$2 FOR SHARE`, id, input.Version).Scan(&body); err != nil {
		extensionError(w, err)
		return
	}
	var agentID int64
	var prompt sql.NullInt64
	if err = tx.QueryRow(`SELECT id,current_prompt_id FROM agents WHERE key=$1 FOR UPDATE`, input.AgentKey).Scan(&agentID, &prompt); err != nil {
		extensionError(w, err)
		return
	}
	if (input.PromptID == nil) != (!prompt.Valid) || (input.PromptID != nil && *input.PromptID != prompt.Int64) {
		writeErr(w, 409, "Role prompt changed; reload before applying preset")
		return
	}
	if input.Append && prompt.Valid {
		var current string
		if err = tx.QueryRow(`SELECT template_text FROM agent_prompts WHERE id=$1`, prompt.Int64).Scan(&current); err != nil {
			extensionError(w, err)
			return
		}
		body = current + "\n\n" + body
	}
	if len(body) > 128<<10 {
		writeErr(w, 413, "Combined role prompt exceeds 128 KiB")
		return
	}
	var version int
	if err = tx.QueryRow(`SELECT COALESCE(max(version),0)+1 FROM agent_prompts WHERE agent_id=$1`, agentID).Scan(&version); err != nil {
		extensionError(w, err)
		return
	}
	var promptID int64
	if err = tx.QueryRow(`INSERT INTO agent_prompts(agent_id,version,template_text,note,updated_by) VALUES($1,$2,$3,'applied prompt preset','operator') RETURNING id`, agentID, version, body).Scan(&promptID); err != nil {
		extensionError(w, err)
		return
	}
	if _, err = tx.Exec(`UPDATE agents SET current_prompt_id=$2 WHERE id=$1`, agentID, promptID); err != nil {
		extensionError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"version": version, "prompt_id": promptID})
}
