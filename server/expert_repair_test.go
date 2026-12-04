package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func expertRepairPreservedConfiguration(t *testing.T, s *Server) string {
	t.Helper()
	var snapshot string
	err := s.m.pg.QueryRow(`SELECT jsonb_build_object(
 'roles',COALESCE((SELECT jsonb_agg(to_jsonb(a) ORDER BY id) FROM agents a),'[]'::jsonb),
 'prompts',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM agent_prompts p),'[]'::jsonb),
 'presets',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM prompt_presets p),'[]'::jsonb),
 'triggers',COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY id) FROM agent_triggers t),'[]'::jsonb),
 'tool_settings',COALESCE((SELECT jsonb_agg(to_jsonb(t)-'agents'-'updated_at' ORDER BY key) FROM tools t),'[]'::jsonb)
)::text`).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestExpertRepairBindingsAddsAvailableDependenciesAndPreservesConfiguration(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	role := expertEnablementFixtureRole(t, s, "code_auditor")
	definition, _ := expertTemplateByKey(role.Key)
	if len(definition.Skills) < 2 {
		t.Fatal("fixture needs both a present and missing template skill")
	}
	if _, err := s.m.pg.Exec(`UPDATE agents SET enabled=false,run_seconds=321,web_search=true WHERE id=$1`, role.ID); err != nil {
		t.Fatal(err)
	}
	var triggerID, presetID int64
	if err := s.m.pg.QueryRow(`INSERT INTO agent_triggers(agent_key,enabled,on_finding,finding_message) VALUES($1,false,true,'retained fixture trigger') RETURNING id`, role.Key).Scan(&triggerID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM agent_triggers WHERE id=$1`, triggerID) })
	if err := s.m.pg.QueryRow(`INSERT INTO prompt_presets(name,body) VALUES($1,'retained fixture preset') RETURNING id`, prefix).Scan(&presetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM prompt_presets WHERE id=$1`, presetID) })
	if err := s.m.pg.AddAgentToToolBinding(role.Key, []string{"record_fact"}); err != nil {
		t.Fatal(err)
	}
	disabled, err := s.m.pg.GetTool("kb_get")
	if err != nil || disabled == nil {
		t.Fatal("fixture missing native knowledge tool", err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`UPDATE tools SET enabled=$2 WHERE key=$1`, disabled.Key, disabled.Enabled)
	})
	if _, err := s.m.pg.Exec(`UPDATE tools SET enabled=false WHERE key=$1`, disabled.Key); err != nil {
		t.Fatal(err)
	}
	// A catalog row alone must not make an unavailable host implementation
	// eligible for binding. The stage manager itself stays alive for cleanup.
	stageManager := s.stage
	s.stage = nil
	t.Cleanup(func() { s.stage = stageManager })
	presentSkill := definition.Skills[0]
	directory := filepath.Join(s.skillDir, presentSkill)
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "SKILL.md"), []byte("---\nname: fixture-skill\ndescription: synthetic fixture\n---\nSynthetic reference."), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.m.pg.ToggleSkillVisibility(role.ID, presentSkill, false); err != nil {
		t.Fatal(err)
	}
	if err := s.m.pg.ToggleSkillVisibility(role.ID, prefix, false); err != nil {
		t.Fatal(err)
	}
	beforeStatus, err := s.expertTemplateStatus(definition, true)
	if err != nil || !slices.Contains(beforeStatus.UnboundSkills, presentSkill) || !slices.Contains(beforeStatus.MissingSkills, definition.Skills[1]) {
		t.Fatal("fixture skill diagnosis was incorrect", beforeStatus, err)
	}
	before := expertRepairPreservedConfiguration(t, s)
	path := "/api/expert-templates/" + role.Key + "/repair"
	if w := reportPortRequest(t, s, "", http.MethodPost, path, nil); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous binding repair accepted", w.Code)
	}
	var previousState string
	for iteration := 0; iteration < 2; iteration++ {
		w := reportPortRequest(t, s, token, http.MethodPost, path, nil)
		var response struct {
			RepairedTools  []string           `json:"repaired_tools"`
			RepairedSkills []string           `json:"repaired_skills"`
			Dependencies   expertDependencies `json:"dependencies"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if response.Dependencies.Ready || !slices.Contains(response.Dependencies.DisabledTools, "kb_get") || !slices.Contains(response.Dependencies.UnavailableRuntimeTools, "stage_share") || !slices.Contains(response.Dependencies.MissingSkills, definition.Skills[1]) || len(response.Dependencies.UnboundSkills) != 0 {
			t.Fatal("repair hid unresolved dependencies", response.Dependencies)
		}
		if iteration == 0 && (!slices.Contains(response.RepairedTools, "kb_search") || !slices.Equal(response.RepairedSkills, []string{presentSkill})) {
			t.Fatal("repair did not add available tools and disabled skill visibility", response)
		}
		if iteration == 1 && (len(response.RepairedTools) != 0 || len(response.RepairedSkills) != 0) {
			t.Fatal("binding repair was not idempotent", response)
		}
		if got := expertRepairPreservedConfiguration(t, s); got != before {
			t.Fatal("repair replaced role, prompt, trigger, preset or tool configuration")
		}
		for _, key := range []string{"kb_get", "stage_share"} {
			tool, err := s.m.pg.GetTool(key)
			if err != nil || tool == nil || slices.Contains(tool.Agents, role.Key) || key == "kb_get" && tool.Enabled {
				t.Fatal("repair granted a disabled or unimplemented dependency", key, tool, err)
			}
		}
		tool, err := s.m.pg.GetTool("record_fact")
		if err != nil || tool == nil || !slices.Contains(tool.Agents, role.Key) {
			t.Fatal("repair lost an existing binding", tool, err)
		}
		var unrelatedVisible bool
		if err := s.m.pg.QueryRow(`SELECT enabled FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, role.ID, prefix).Scan(&unrelatedVisible); err != nil || unrelatedVisible {
			t.Fatal("repair changed unrelated skill visibility", unrelatedVisible, err)
		}
		var state string
		if err := s.m.pg.QueryRow(`SELECT jsonb_build_object(
 'tools',COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY key) FROM tools t),'[]'::jsonb),
 'skills',COALESCE((SELECT jsonb_agg(to_jsonb(v) ORDER BY agent_id,skill_name) FROM agent_skill_visibility v),'[]'::jsonb)
)::text`).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if iteration == 1 && state != previousState {
			t.Fatal("repeated repair rewrote already-correct bindings")
		}
		previousState = state
	}
}

func TestExpertRepairBindingsRejectsMissingUnknownAndBuiltinRoles(t *testing.T) {
	s, token, _ := pocTestServer(t)
	for _, key := range []string{"unknown_fixture_role", "kb_curator"} {
		w := reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/"+key+"/repair", nil)
		if w.Code != http.StatusNotFound {
			t.Fatal("repair accepted an unknown or uninstalled role", key, w.Code, w.Body.String())
		}
	}
	role := expertEnablementFixtureRole(t, s, "kb_curator")
	if _, err := s.m.pg.Exec(`UPDATE agents SET builtin=true WHERE id=$1`, role.ID); err != nil {
		t.Fatal(err)
	}
	before := expertEnablementPreservation(t, s)
	w := reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/"+role.Key+"/repair", nil)
	if w.Code != http.StatusConflict || expertEnablementPreservation(t, s) != before {
		t.Fatal("repair changed a same-name builtin role", w.Code, w.Body.String())
	}
}
