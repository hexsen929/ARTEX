package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/hexsen929/openai/db"
)

func expertEnablementFixtureRole(t *testing.T, s *Server, key string) *db.Agent {
	t.Helper()
	if old, err := s.m.pg.GetAgentByKey(key); err != nil || old != nil {
		t.Fatalf("fixture role %s is not fresh: %+v %v", key, old, err)
	}
	role, err := s.m.pg.CreateAgent(key, key, "synthetic enablement fixture")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM agents WHERE id=$1`, role.ID)
		_ = s.m.pg.RemoveAgentFromToolBindings(key)
	})
	if _, err := s.m.pg.SavePrompt(role.ID, "retained synthetic prompt", "fixture", "operator"); err != nil {
		t.Fatal(err)
	}
	return role
}

func expertEnablementPreservation(t *testing.T, s *Server) string {
	t.Helper()
	var snapshot string
	// trg_agents_upd refreshes updated_at on every role update. Compare all
	// configuration fields while excluding that timestamp and the intended flag.
	err := s.m.pg.QueryRow(`SELECT jsonb_build_object(
 'roles',COALESCE((SELECT jsonb_agg(to_jsonb(a)-'enabled'-'updated_at' ORDER BY id) FROM agents a),'[]'::jsonb),
 'builtins',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'enabled',enabled) ORDER BY id) FROM agents WHERE builtin),'[]'::jsonb),
 'prompts',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM agent_prompts p),'[]'::jsonb),
 'tools',COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY key) FROM tools t),'[]'::jsonb),
 'presets',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM prompt_presets p),'[]'::jsonb),
 'triggers',COALESCE((SELECT jsonb_agg(to_jsonb(t) ORDER BY id) FROM agent_triggers t),'[]'::jsonb),
 'skills',COALESCE((SELECT jsonb_agg(to_jsonb(v) ORDER BY agent_id,skill_name) FROM agent_skill_visibility v),'[]'::jsonb)
)::text`).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestExpertBulkDisablePreservesConfigurationAndStopsOnlyExpertRuns(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	var definitions []expertTemplate
	if err := json.Unmarshal(expertDefinitions, &definitions); err != nil || len(definitions) != 7 {
		t.Fatal("expected the seven expert templates", err)
	}
	for _, definition := range definitions {
		expertEnablementFixtureRole(t, s, definition.Key)
	}
	other := expertEnablementFixtureRole(t, s, prefix)
	if _, err := s.m.pg.Exec(`UPDATE agents SET enabled=false WHERE key=$1`, definitions[0].Key); err != nil {
		t.Fatal(err)
	}
	var presetID int64
	if err := s.m.pg.QueryRow(`INSERT INTO prompt_presets(name,body) VALUES($1,'retained preset') RETURNING id`, prefix).Scan(&presetID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM prompt_presets WHERE id=$1`, presetID) })
	if err := s.m.pg.AddAgentToToolBinding(definitions[1].Key, []string{"record_fact"}); err != nil {
		t.Fatal(err)
	}
	expertConversation, err := s.m.pg.CreateConversation(definitions[1].Key, "synthetic expert", nil)
	if err != nil {
		t.Fatal(err)
	}
	otherConversation, err := s.m.pg.CreateConversation(other.Key, "synthetic other", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.m.pg.DeleteConversation(expertConversation.ID)
		_ = s.m.pg.DeleteConversation(otherConversation.ID)
	})
	expertContext, expertCancel := context.WithCancelCause(context.Background())
	otherContext, otherCancel := context.WithCancelCause(context.Background())
	defer expertCancel(nil)
	defer otherCancel(nil)
	s.chatMu.Lock()
	s.chatCancel[s.convBusyKey(expertConversation.ID)] = expertCancel
	s.chatCancel[s.convBusyKey(otherConversation.ID)] = otherCancel
	s.chatMu.Unlock()
	s.queueMu.Lock()
	s.triggerQ[definitions[1].Key] = []triggeredRun{{agentKey: definitions[1].Key}}
	s.triggerQ[other.Key] = []triggeredRun{{agentKey: other.Key}}
	s.queueMu.Unlock()
	t.Cleanup(func() {
		s.chatMu.Lock()
		delete(s.chatCancel, s.convBusyKey(expertConversation.ID))
		delete(s.chatCancel, s.convBusyKey(otherConversation.ID))
		s.chatMu.Unlock()
		s.queueMu.Lock()
		delete(s.triggerQ, other.Key)
		s.queueMu.Unlock()
	})
	preserved := expertEnablementPreservation(t, s)
	if w := reportPortRequest(t, s, "", http.MethodPost, "/api/expert-templates/disable", nil); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous disable accepted", w.Code)
	}
	for iteration := 0; iteration < 2; iteration++ {
		w := reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/disable", nil)
		var response struct {
			Enabled       bool `json:"enabled"`
			DisabledCount int  `json:"disabled_count"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Enabled || response.DisabledCount != 7 {
			t.Fatal("bulk disable failed", w.Code, w.Body.String())
		}
		for _, definition := range definitions {
			role, err := s.m.pg.GetAgentByKey(definition.Key)
			if err != nil || role == nil || role.Enabled || s.expertRoleAvailable(definition.Key) {
				t.Fatal("expert remains enabled", definition.Key, role, err)
			}
		}
		if got := expertEnablementPreservation(t, s); got != preserved {
			t.Fatal("disable modified retained configuration")
		}
	}
	if expertContext.Err() == nil || otherContext.Err() != nil || !s.expertRoleAvailable(other.Key) {
		t.Fatal("disable did not isolate expert running turns")
	}
	s.queueMu.Lock()
	expertQueue, otherQueue := len(s.triggerQ[definitions[1].Key]), len(s.triggerQ[other.Key])
	s.queueMu.Unlock()
	if expertQueue != 0 || otherQueue != 1 {
		t.Fatal("disable did not isolate expert queue", expertQueue, otherQueue)
	}
	w := reportPortRequest(t, s, token, http.MethodGet, "/api/expert-templates", nil)
	var listing struct {
		Enabled        bool                        `json:"enabled"`
		InstalledCount int                         `json:"installed_count"`
		EnabledCount   int                         `json:"enabled_count"`
		Items          []expertEnabledTemplateItem `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &listing) != nil || listing.Enabled || listing.InstalledCount != 7 || listing.EnabledCount != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, item := range listing.Items {
		if !item.Installed || !item.Manageable || item.Enabled {
			t.Fatal("wrong retained role state", item.Key)
		}
	}
}

func TestExpertEnablementProtectsBuiltinsAndRequiresDependencies(t *testing.T) {
	s, token, _ := pocTestServer(t)
	protected := expertEnablementFixtureRole(t, s, "code_auditor")
	if _, err := s.m.pg.Exec(`UPDATE agents SET builtin=true WHERE id=$1`, protected.ID); err != nil {
		t.Fatal(err)
	}
	role := expertEnablementFixtureRole(t, s, "kb_curator")
	if _, err := s.m.pg.Exec(`UPDATE agents SET enabled=false WHERE id=$1`, role.ID); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		w := reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/code_auditor/enabled", map[string]bool{"enabled": enabled})
		if w.Code != 409 {
			t.Fatal("same-name builtin was editable", w.Code, w.Body.String())
		}
	}
	w := reportPortRequest(t, s, token, http.MethodPost, "/api/expert-templates/disable", nil)
	current, err := s.m.pg.GetAgentByKey(protected.Key)
	if w.Code != 200 || err != nil || current == nil || !current.Enabled || !s.expertRoleAvailable(protected.Key) {
		t.Fatal("bulk disable changed same-name builtin", w.Code, current, err)
	}
	path := fmt.Sprintf("/api/expert-templates/%s/enabled", role.Key)
	w = reportPortRequest(t, s, token, http.MethodPost, path, map[string]bool{"enabled": true})
	var rejected struct {
		Dependencies expertDependencies `json:"dependencies"`
	}
	if w.Code != 409 || json.Unmarshal(w.Body.Bytes(), &rejected) != nil || rejected.Dependencies.Ready || len(rejected.Dependencies.UnboundTools) == 0 {
		t.Fatal("incomplete expert enabled", w.Code, w.Body.String())
	}
	definition, _ := expertTemplateByKey(role.Key)
	if err := s.m.pg.AddAgentToToolBinding(role.Key, definition.Tools); err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, http.MethodPost, path, map[string]bool{"enabled": true})
	if w.Code != 200 || !s.expertRoleAvailable(role.Key) {
		t.Fatal("ready expert not enabled", w.Code, w.Body.String())
	}
	if err := s.m.pg.RemoveAgentFromTool(role.Key, "kb_update"); err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, http.MethodPost, path, map[string]bool{"enabled": false})
	if w.Code != 200 || s.expertRoleAvailable(role.Key) {
		t.Fatal("missing dependency prevented disable", w.Code, w.Body.String())
	}
}
