package server

import (
	"database/sql"
	"errors"
	"net/http"
)

// Repair is an explicit additive action. It never replaces role configuration
// or enables globally disabled tools, and never fabricates unavailable tools.
func (s *Server) repairExpertTemplateBindings(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	definition, ok := expertTemplateByKey(key)
	if !ok {
		writeErr(w, 404, "Unknown expert template")
		return
	}
	runtime := s.expertRuntimeTools()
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
	var id int64
	var builtin bool
	if err = tx.QueryRowContext(r.Context(), `SELECT id,builtin FROM agents WHERE key=$1 FOR UPDATE`, key).Scan(&id, &builtin); err != nil {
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
	repairedTools, repairedSkills := []string{}, []string{}
	for _, name := range definition.Tools {
		if !runtime[name] {
			continue
		}
		result, err := tx.ExecContext(r.Context(), `UPDATE tools SET agents=agents||jsonb_build_array($1::text)
 WHERE key=$2 AND enabled AND NOT (agents ? $1)`, key, name)
		if err != nil {
			extensionError(w, err)
			return
		}
		if count, err := result.RowsAffected(); err != nil {
			extensionError(w, err)
			return
		} else if count > 0 {
			repairedTools = append(repairedTools, name)
		}
	}
	for _, name := range definition.Skills {
		if !s.expertSkillAvailable(name) {
			continue
		}
		result, err := tx.ExecContext(r.Context(), `INSERT INTO agent_skill_visibility(agent_id,skill_name,enabled) VALUES($1,$2,true)
 ON CONFLICT(agent_id,skill_name) DO UPDATE SET enabled=true WHERE NOT agent_skill_visibility.enabled`, id, name)
		if err != nil {
			extensionError(w, err)
			return
		}
		if count, err := result.RowsAffected(); err != nil {
			extensionError(w, err)
			return
		} else if count > 0 {
			repairedSkills = append(repairedSkills, name)
		}
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	status, err := s.expertTemplateStatus(definition, true)
	if err != nil {
		writeJSON(w, 503, map[string]any{"error": "Bindings repaired, but dependency inspection failed", "key": key, "repaired_tools": repairedTools, "repaired_skills": repairedSkills})
		return
	}
	writeJSON(w, 200, map[string]any{"key": key, "repaired_tools": repairedTools, "repaired_skills": repairedSkills, "dependencies": status})
}
