package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/hexsen929/openai/db"
)

//go:embed expert_templates.json
var expertDefinitions []byte

type expertTemplate struct {
	Key           string            `json:"key"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Prompt        string            `json:"prompt"`
	RunSeconds    int               `json:"run_seconds"`
	WebSearch     bool              `json:"web_search"`
	RunMode       string            `json:"trigger_run_mode"`
	MergeMode     string            `json:"trigger_merge_mode"`
	Parallel      int               `json:"trigger_max_parallel"`
	Skills        []string          `json:"skills"`
	Tools         []string          `json:"tools"`
	Triggers      []db.AgentTrigger `json:"triggers"`
	OptionalTools []string          `json:"optional_tools,omitempty"`
}

func (s *Server) registerExpertExtensions(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/expert-templates", func(w http.ResponseWriter, r *http.Request) {
		var rows []expertTemplate
		_ = json.Unmarshal(expertDefinitions, &rows)
		roles, err := s.m.pg.ListAgents()
		if err != nil {
			writeErr(w, 503, "Could not read role")
			return
		}
		installed := make(map[string]*db.Agent, len(roles))
		for _, role := range roles {
			installed[role.Key] = role
		}
		items := make([]expertEnabledTemplateItem, 0, len(rows))
		installedCount, enabledCount := 0, 0
		for _, row := range rows {
			role := installed[row.Key]
			status, err := s.expertTemplateStatus(row, role != nil)
			if err != nil {
				writeErr(w, 503, "Could not inspect template dependencies")
				return
			}
			item := expertEnabledTemplateItem{expertTemplateItem: expertTemplateItem{expertTemplate: row, Dependencies: status}, Installed: role != nil}
			if role != nil {
				item.Enabled = role.Enabled
				item.Manageable = !role.Builtin
				if item.Manageable {
					installedCount++
					if role.Enabled {
						enabledCount++
					}
				}
			}
			items = append(items, item)
		}
		writeJSON(w, 200, map[string]any{"items": items, "enabled": enabledCount > 0, "installed_count": installedCount, "enabled_count": enabledCount})
	})
	mux.HandleFunc("POST /api/expert-templates/{key}/install", s.installExpertTemplate)
	mux.HandleFunc("POST /api/expert-templates/{key}/repair", s.repairExpertTemplateBindings)
	mux.HandleFunc("POST /api/expert-templates/disable", s.disableExpertTemplates)
	mux.HandleFunc("POST /api/expert-templates/{key}/enabled", s.setExpertTemplateEnabled)
	mux.HandleFunc("GET /api/prompt-presets", s.listPromptPresets)
	mux.HandleFunc("POST /api/prompt-presets", s.savePromptPreset)
	mux.HandleFunc("PUT /api/prompt-presets/{id}", s.savePromptPreset)
	mux.HandleFunc("DELETE /api/prompt-presets/{id}", s.deletePromptPreset)
	mux.HandleFunc("POST /api/prompt-presets/{id}/apply", s.applyPromptPreset)
	mux.HandleFunc("GET /api/prompt-presets/role/{key}", func(w http.ResponseWriter, r *http.Request) {
		var id int64
		var promptID *int64
		var body string
		err := s.m.pg.QueryRowContext(r.Context(), `SELECT a.id,a.current_prompt_id,COALESCE(p.template_text,'') FROM agents a LEFT JOIN agent_prompts p ON p.id=a.current_prompt_id WHERE a.key=$1`, r.PathValue("key")).Scan(&id, &promptID, &body)
		if err != nil {
			extensionError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"agent_id": id, "prompt_id": promptID, "prompt": body})
	})
}
func (s *Server) installExpertTemplate(w http.ResponseWriter, r *http.Request) {
	var defs []expertTemplate
	_ = json.Unmarshal(expertDefinitions, &defs)
	for _, v := range defs {
		if v.Key != r.PathValue("key") {
			continue
		}
		old, err := s.m.pg.GetAgentByKey(v.Key)
		if err != nil {
			writeErr(w, 503, "Could not read role")
			return
		}
		if old != nil {
			status, err := s.expertTemplateStatus(v, true)
			if err != nil {
				writeErr(w, 503, "Could not inspect role dependencies")
				return
			}
			writeJSON(w, 200, map[string]any{"existing": true, "agent": old, "dependencies": status, "missing_tools": status.UnavailableTools()})
			return
		}
		status, err := s.expertTemplateStatus(v, false)
		if err != nil {
			writeErr(w, 503, "Could not inspect template dependencies")
			return
		}
		// One transaction protects partial installs and same-name races.
		tx, err := s.m.pg.BeginTx(r.Context(), nil)
		if err != nil {
			writeErr(w, 503, "Could not create role")
			return
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(7337741058)`); err != nil {
			writeErr(w, 503, "Could not lock role creation")
			return
		}
		var id int64
		err = tx.QueryRow(`INSERT INTO agents(key,name,description,role,builtin,enabled,run_seconds,web_search,trigger_run_mode,trigger_merge_mode,trigger_max_parallel) VALUES($1,$2,$3,'assistant',false,$9,$4,$5,$6,$7,$8) ON CONFLICT(key) DO NOTHING RETURNING id`, v.Key, v.Name, v.Description, v.RunSeconds, v.WebSearch, v.RunMode, v.MergeMode, v.Parallel, status.Ready).Scan(&id)
		if err != nil {
			writeErr(w, 409, "Role already exists or creation failed")
			return
		}
		var promptID int64
		if err = tx.QueryRow(`INSERT INTO agent_prompts(agent_id,version,template_text,note,updated_by) VALUES($1,1,$2,'expert template','operator') RETURNING id`, id, v.Prompt).Scan(&promptID); err != nil {
			writeErr(w, 503, "Could not save role prompt")
			return
		}
		if _, err = tx.Exec(`UPDATE agents SET current_prompt_id=$2 WHERE id=$1`, id, promptID); err != nil {
			writeErr(w, 503, "Could not select role prompt")
			return
		}
		// Bind only catalog tools that exist now. Missing dependencies are reported.
		missing := []string{}
		for _, name := range v.Tools {
			res, e := tx.Exec(`UPDATE tools SET agents=CASE WHEN agents ? $1 THEN agents ELSE agents||jsonb_build_array($1::text) END WHERE key=$2`, v.Key, name)
			if e != nil {
				writeErr(w, 503, "Could not bind tools")
				return
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				missing = append(missing, name)
			}
		}
		for _, skill := range v.Skills {
			if _, err = tx.Exec(`INSERT INTO agent_skill_visibility(agent_id,skill_name) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, skill); err != nil {
				writeErr(w, 503, "Could not bind skills")
				return
			}
		}
		if err = tx.Commit(); err != nil {
			writeErr(w, 503, "Could not finish role installation")
			return
		}
		// Trigger definitions stay visible in the template. Operators configure
		// native triggers explicitly, preserving the base trigger defaults.
		writeJSON(w, 200, map[string]any{"created": true, "key": v.Key, "missing_tools": missing, "trigger_templates": v.Triggers, "dependencies": status, "enabled": status.Ready})
		return
	}
	writeErr(w, 404, fmt.Sprintf("Unknown expert template %q", r.PathValue("key")))
}
