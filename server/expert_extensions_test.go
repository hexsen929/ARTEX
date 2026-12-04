package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpertTemplateConflictsAndNativePromptPresetVersions(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	old, err := s.m.pg.GetAgentByKey("code_auditor")
	if err != nil {
		t.Fatal(err)
	}
	if old != nil {
		t.Fatal("fixture expects a fresh expert template namespace")
	}
	w := reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/code_auditor/install", nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	role, err := s.m.pg.GetAgentByKey("code_auditor")
	if err != nil || role == nil || role.Builtin || role.Role != "assistant" {
		t.Fatal(role, err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM agents WHERE id=$1`, role.ID) })
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`UPDATE tools SET agents=agents-'code_auditor' WHERE agents ? 'code_auditor'`)
	})
	if _, err = s.m.pg.SavePrompt(role.ID, "operator custom prompt", "fixture", "operator"); err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/code_auditor/install", nil)
	current, _ := s.m.pg.CurrentPrompt(role.ID)
	if w.Code != 200 || current != "operator custom prompt" {
		t.Fatal("template overwrote existing role", w.Code, current)
	}
	// List the installed role's actual bindings, rather than the pre-install
	// template's hypothetical bindings. Inspecting it must not rebind a tool
	// the operator deliberately removed or enable the installed role.
	if err = s.m.pg.RemoveAgentFromTool(role.Key, "record_fact"); err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, http.MethodGet, "/api/expert-templates", nil)
	var templates struct {
		Items []expertTemplateItem `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &templates) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	found := false
	for _, item := range templates.Items {
		if item.Key == role.Key {
			found = true
			if item.Dependencies.Ready || !strings.Contains(strings.Join(item.Dependencies.UnboundTools, ","), "record_fact") {
				t.Fatalf("installed role's removed binding was ignored: %+v", item.Dependencies)
			}
		}
	}
	if !found {
		t.Fatal("installed expert absent from template listing")
	}
	unchanged, err := s.m.pg.GetAgentByKey(role.Key)
	if err != nil || unchanged == nil || unchanged.Enabled != role.Enabled {
		t.Fatal("dependency inspection changed role enablement", unchanged, err)
	}
	w = reportPortRequest(t, s, token, http.MethodPost, "/api/prompt-presets", map[string]any{"name": prefix, "body": "Fixture supplemental prompt"})
	var preset promptPreset
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &preset) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM prompt_presets WHERE id=$1`, preset.ID) })
	var promptID int64
	if err = s.m.pg.QueryRow(`SELECT current_prompt_id FROM agents WHERE id=$1`, role.ID).Scan(&promptID); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/prompt-presets/%d/apply", preset.ID)
	input := map[string]any{"version": preset.Version, "agent_key": role.Key, "expected_prompt_id": promptID, "append": true}
	w = reportPortRequest(t, s, token, http.MethodPost, path, input)
	current, _ = s.m.pg.CurrentPrompt(role.ID)
	if w.Code != 200 || !strings.Contains(current, "operator custom prompt") || !strings.Contains(current, "Fixture supplemental prompt") {
		t.Fatal(w.Code, w.Body.String(), current)
	}
	w = reportPortRequest(t, s, token, http.MethodPost, path, input)
	if w.Code != 409 {
		t.Fatal("stale prompt append applied", w.Code)
	}
}
func TestSkillSearchConfinedIndexAndCategoryPersistence(t *testing.T) {
	s, token, _ := pocTestServer(t)
	path := filepath.Join(s.skillDir, "fixture-skill")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("---\nname: fixture-skill\ndescription: synthetic reference\n---\nEvidence SEARCH_FIXTURE_MARKER"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("OUTSIDE_SECRET_MARKER"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(path, "outside.md")); err != nil {
		t.Fatal(err)
	}
	n, err := s.indexOperatorSkills(t.Context())
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	hits, err := s.searchOperatorSkills(t.Context(), "SEARCH_FIXTURE_MARKER", 10)
	if err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	hits, err = s.searchOperatorSkills(t.Context(), "OUTSIDE_SECRET_MARKER", 10)
	if err != nil || len(hits) != 0 {
		t.Fatal("external file indexed", hits, err)
	}
	w := reportPortRequest(t, s, token, http.MethodPut, "/api/skills/fixture-skill/category", map[string]string{"category": "manual-fixture"})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err = s.indexOperatorSkills(t.Context()); err != nil {
		t.Fatal(err)
	}
	hits, err = s.searchOperatorSkills(t.Context(), "SEARCH_FIXTURE_MARKER", 10)
	if err != nil || len(hits) != 1 || hits[0].Category != "manual-fixture" {
		t.Fatal("manual category overwritten", hits, err)
	}
}
