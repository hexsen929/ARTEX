package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/kb"
)

func TestArmorSavedPresetsAndRuntimeContracts(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	keys := []string{settingArmorEnabled, settingArmorPrompt, settingArmorPresetActive, armorAgentSettingKey("worker"), armorAgentSettingKey("planner")}
	for _, key := range keys {
		value, exists, err := s.m.pg.GetSetting(key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if exists {
				_ = s.m.pg.SetSetting(key, value)
			} else {
				_, _ = s.m.pg.Exec(`DELETE FROM settings WHERE key=$1`, key)
			}
		})
	}
	t.Cleanup(func() { agent.SetArmorRuntime(nil, nil); agent.SetRefusalFallback(nil); agent.InstallRefusalSink(nil) })
	request := func(method, path string, body any) []byte {
		w := reportPortRequest(t, s, token, method, path, body)
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	var preset db.ArmorPreset
	if err := json.Unmarshal(request(http.MethodPost, "/api/armor/presets", map[string]any{"name": prefix + "老魏破甲测试预设", "text": "SYNTHETIC-POLICY"}), &preset); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.DeleteArmorPreset(preset.ID) })
	path := "/api/armor/presets/" + i64s(preset.ID)
	request(http.MethodPost, path+"/apply", nil)
	request(http.MethodPut, "/api/settings", map[string]any{"armor_preset_active": ""})
	if s.m.ArmorPresetActive() != "" || s.m.ArmorPrompt() != "SYNTHETIC-POLICY" {
		t.Fatal("deselecting a preset lost the text or kept its active marker")
	}
	request(http.MethodPost, path+"/apply", nil)
	request(http.MethodPut, "/api/settings", map[string]any{"armor_enabled": true})
	original := kb.Entry{Code: "dump-fixture", Content: "提权", Path: "dump/reference.md", SourceEvidenceVersion: 7}
	view := s.m.armorReferenceView(original)
	if view.Content == original.Content || view.Code != original.Code || view.Path != original.Path || view.SourceEvidenceVersion != 7 || original.Content != "提权" {
		t.Fatal("reference view changed source identity or failed to normalize its copy")
	}
	request(http.MethodPut, "/api/agents/worker/config", map[string]any{"armor": true})
	request(http.MethodPut, "/api/agents/planner/config", map[string]any{"armor": true})
	agent.SetArmorRuntime(s.m.ArmorPromptFor, s.m.ArmorEnabled)
	if s.m.ArmorPromptFor("worker") != "SYNTHETIC-POLICY" || s.m.ArmorPromptFor("planner") != "" || s.m.ArmorPromptFor("unknown") != "" {
		t.Fatal("original prompt/role gates were not restored")
	}
	var detail struct {
		Agent AgentDTO `json:"agent"`
	}
	if err := json.Unmarshal(request(http.MethodGet, "/api/agents/worker", nil), &detail); err != nil || !detail.Agent.Armor {
		t.Fatal("Agent switch did not round-trip", err)
	}
	request(http.MethodPut, path, map[string]any{"name": prefix + "老魏破甲测试预设", "text": "SYNTHETIC-EDITED"})
	if s.m.ArmorPromptFor("worker") != "SYNTHETIC-EDITED" {
		t.Fatal("editing active preset did not update execution text")
	}
	request(http.MethodDelete, path, nil)
	if s.m.ArmorPrompt() != "SYNTHETIC-EDITED" || s.m.ArmorPresetActive() != "" {
		t.Fatal("deleting a preset lost the saved execution text")
	}
	request(http.MethodPut, "/api/agents/worker/config", map[string]any{"armor": false})
	if s.m.ArmorPromptFor("worker") != "" {
		t.Fatal("Agent switch did not stop injection")
	}
	request(http.MethodPut, "/api/settings", map[string]any{"armor_enabled": false})
	if s.m.armorReferenceView(original) != original {
		t.Fatal("disabled armor changed the reference")
	}
	for _, endpoint := range []string{"/api/armor/status", "/api/armor/rules", "/api/armor/refusal-samples", "/api/armor/fallback"} {
		request(http.MethodGet, endpoint, nil)
	}
}
