package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestSecretRevealRequiresLoginAndExplicitSelection(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	const secret = "synthetic-reveal-secret"
	mcpID, err := pg.SaveMCP(&db.MCPServer{Name: "t-reveal", Transport: "stdio", Command: "synthetic",
		Env: json.RawMessage(`{"TOKEN":"` + secret + `"}`)})
	if err != nil {
		t.Fatal(err)
	}
	profileID, err := pg.SaveProfile(&db.LLMProfile{Name: "t-reveal", Format: "openai", Model: "synthetic", APIKey: secret})
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.m.CreateTask("reveal fixture", "synthetic credential", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	cred, err := pg.UpsertTaskCredential(taskID, db.TaskCredentialInput{Domain: "reveal.example", Username: "synthetic", Password: secret})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.m.CreateTask("another reveal fixture", "separate task", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	otherID, _ := strconv.ParseInt(other.ID, 10, 64)
	t.Cleanup(func() { pg.DeleteTask(otherID) })
	toolBody, _ := json.Marshal(map[string]any{
		"key": "t_reveal_secret", "description": "synthetic reveal fixture", "kind": "http", "enabled": false,
		"schema": map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		"agents": []string{}, "exec": map[string]any{"method": "GET", "url": "https://synthetic.invalid/{q}", "headers": map[string]string{"Authorization": secret}, "body": secret},
	})
	if resp := request("POST", "/api/tools/custom", string(toolBody)); resp.Code != 200 {
		t.Fatalf("synthetic tool creation: HTTP %d", resp.Code)
	}
	t.Cleanup(func() { pg.Exec(`DELETE FROM tools WHERE key='t_reveal_secret'`) })
	oldSetting, hadSetting, err := pg.GetSetting("brave_search_api_key")
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.SetSetting("brave_search_api_key", secret); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadSetting {
			pg.SetSetting("brave_search_api_key", oldSetting)
		} else {
			pg.Exec(`DELETE FROM settings WHERE key='brave_search_api_key'`)
		}
	})
	t.Cleanup(func() {
		pg.DeleteMCP(mcpID)
		pg.Exec(`DELETE FROM llm_profiles WHERE id=$1`, profileID)
		pg.DeleteTask(taskID)
	})
	selection := secretRevealRequest{Resource: "mcp", ID: strconv.FormatInt(mcpID, 10), Field: "env", Key: "TOKEN"}
	body, _ := json.Marshal(selection)
	r := httptest.NewRequest(http.MethodPost, "/api/secrets/reveal", strings.NewReader(string(body)))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), secret) {
		t.Fatal("an unauthenticated request revealed a credential")
	}
	for _, input := range []secretRevealRequest{
		selection,
		{Resource: "llm_profile", ID: strconv.FormatInt(profileID, 10), Field: "api_key"},
		{Resource: "task_credential", ID: strconv.FormatInt(cred.ID, 10), TaskID: task.ID, Field: "password"},
		{Resource: "tool", ID: "t_reveal_secret", Field: "header", Key: "Authorization"},
		{Resource: "tool", ID: "t_reveal_secret", Field: "body"},
		{Resource: "setting", ID: "brave_search_api_key", Field: "value"},
	} {
		body, _ := json.Marshal(input)
		resp := request("POST", "/api/secrets/reveal", string(body))
		var result map[string]string
		_ = json.Unmarshal(resp.Body.Bytes(), &result)
		if resp.Code != 200 || result["value"] != secret || !strings.Contains(resp.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("explicit reveal failed or cacheable: resource=%s HTTP %d", input.Resource, resp.Code)
		}
	}
	for _, input := range []secretRevealRequest{
		{Resource: "task_credential", ID: strconv.FormatInt(cred.ID, 10), TaskID: other.ID, Field: "password"},
		{Resource: "task_credential", ID: strconv.FormatInt(cred.ID, 10), TaskID: "99999999", Field: "password"},
		{Resource: "task_credential", ID: strconv.FormatInt(cred.ID, 10), TaskID: task.ID, Field: "note"},
		{Resource: "setting", ID: "auth.password_hash", Field: "value"},
		{Resource: "llm_profile", ID: strconv.FormatInt(profileID, 10), Field: "unrecognized"},
		{Resource: "mcp", ID: strconv.FormatInt(mcpID, 10), Field: "env", Key: "MISSING"},
	} {
		body, _ := json.Marshal(input)
		resp := request("POST", "/api/secrets/reveal", string(body))
		if resp.Code != 404 || strings.Contains(resp.Body.String(), secret) {
			t.Fatal("invalid selection returned data")
		}
	}
	for _, path := range []string{"/api/mcp", "/api/llm/profiles", "/api/tools", "/api/settings", "/api/tasks/" + task.ID + "/credentials"} {
		resp := request("GET", path, "")
		if resp.Code != 200 || strings.Contains(resp.Body.String(), secret) {
			t.Fatalf("viewing a credential changed masked list behavior: %s", path)
		}
	}
	if resp := request("GET", "/api/secrets/reveal", ""); strings.Contains(resp.Body.String(), secret) || resp.Code == 200 {
		t.Fatal("reveal was available as an ordinary GET")
	}
}
