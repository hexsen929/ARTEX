package server

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	actool "github.com/Autumn-27/norma/tool"
)

func expertCredentialToolMap(s *Server) map[string]actool.CoreTool {
	out := map[string]actool.CoreTool{}
	for _, tool := range s.expertCredentialTools() {
		out[tool.Name()] = tool
	}
	return out
}

func callExpertCredentialTool(t *testing.T, tool actool.CoreTool, ctx context.Context, input string, wantError bool) string {
	t.Helper()
	result, err := tool.Call(ctx, json.RawMessage(input), nil)
	if err != nil || result.IsError != wantError {
		t.Fatalf("tool %s error=%v result_error=%v result=%s", tool.Name(), err, result.IsError, result.Flatten())
	}
	return result.Flatten()
}

func TestExpertCredentialToolsEncryptMaskAndIsolateTaskInventory(t *testing.T) {
	skipWithoutDSN(t)
	s, _, _ := pocTestServer(t)
	first, err := s.m.CreateTask("synthetic expert credential owner", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	firstID, _ := strconv.ParseInt(first.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(firstID) })
	second, err := s.m.CreateTask("synthetic foreign credential owner", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	secondID, _ := strconv.ParseInt(second.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(secondID) })
	ctx := agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: firstID, ExplorationID: first.ExpID})
	other := agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: secondID, ExplorationID: second.ExpID})
	tools := expertCredentialToolMap(s)
	input := `{"kind":"password","domain":"credential-fixture.invalid","username":"private-fixture-user","secret":"private-fixture-secret","note":"private-fixture-note"}`
	callExpertCredentialTool(t, tools["add_credential"], t.Context(), input, true)
	body := callExpertCredentialTool(t, tools["add_credential"], ctx, input, false)
	var saved db.CapturedCredential
	if err := json.Unmarshal([]byte(body), &saved); err != nil || saved.ID <= 0 || saved.TaskID != firstID || saved.Verified || !saved.HasSecret {
		t.Fatal("unexpected credential metadata", saved, err)
	}
	assertMasked := func(body string) {
		t.Helper()
		for _, private := range []string{"private-fixture-user", "private-fixture-secret", "private-fixture-note", "enc:v1:"} {
			if strings.Contains(body, private) {
				t.Fatal("credential output disclosed a sensitive field")
			}
		}
	}
	assertMasked(body)
	var ciphertext string
	if err := s.m.pg.QueryRow(`SELECT secret FROM credential_inventory WHERE id=$1 AND task_id=$2`, saved.ID, firstID).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ciphertext, "enc:v1:") || strings.Contains(ciphertext, "private-fixture-") {
		t.Fatal("credential payload was not encrypted")
	}
	accounts, err := s.m.pg.TaskCredentials(firstID)
	if err != nil || len(accounts) != 0 {
		t.Fatal("inventory tool created a test account", err)
	}
	body = callExpertCredentialTool(t, tools["list_credentials"], ctx, `{}`, false)
	var page db.CapturedCredentialPage
	if err := json.Unmarshal([]byte(body), &page); err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != saved.ID {
		t.Fatal("owner inventory read failed", page, err)
	}
	assertMasked(body)
	body = callExpertCredentialTool(t, tools["list_credentials"], other, `{}`, false)
	if err := json.Unmarshal([]byte(body), &page); err != nil || page.Total != 0 || len(page.Items) != 0 {
		t.Fatal("foreign inventory leaked", page, err)
	}
	body = callExpertCredentialTool(t, tools["credential_reuse_plan"], ctx, `{"domain":"credential-fixture.invalid"}`, false)
	var plan struct {
		Items        []db.CredentialReuseSuggestion `json:"items"`
		ActionsTaken int                            `json:"actions_taken"`
	}
	if err := json.Unmarshal([]byte(body), &plan); err != nil || len(plan.Items) != 1 || plan.Items[0].CredentialID != saved.ID || plan.ActionsTaken != 0 {
		t.Fatal("metadata reuse plan failed", plan, err)
	}
	assertMasked(body)
	for _, injected := range []string{
		`{"kind":"password","domain":"credential-fixture.invalid","secret":"private-fixture-secret","task_id":1}`,
		`{"kind":"password","domain":"credential-fixture.invalid","secret":"private-fixture-secret","source_task_id":1}`,
		`{"kind":"password","domain":"credential-fixture.invalid","secret":"private-fixture-secret","verified":true}`,
	} {
		assertMasked(callExpertCredentialTool(t, tools["add_credential"], ctx, injected, true))
	}
	foreignIntent, err := second.Store.AddNode(db.KindIntent, map[string]any{"summary": "synthetic foreign provenance"}, 0, "pending", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	foreignInput, _ := json.Marshal(map[string]any{"kind": "password", "domain": "credential-fixture.invalid", "secret": "private-fixture-secret", "source_intent_id": foreignIntent})
	assertMasked(callExpertCredentialTool(t, tools["add_credential"], ctx, string(foreignInput), true))
	page, err = s.m.pg.ListCapturedCredentials(t.Context(), firstID, 50, 0)
	if err != nil || page.Total != 1 {
		t.Fatal("rejected input changed inventory", page.Total, err)
	}
}

func TestExpertCredentialToolsRecheckConversationAndLifecycle(t *testing.T) {
	skipWithoutDSN(t)
	s, _, _ := pocTestServer(t)
	task, err := s.m.CreateTask("synthetic trusted expert tool task", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(taskID) })
	conv, err := s.m.pg.CreateConversationGated("worker", "synthetic expert tool conversation", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.DeleteConversation(conv.ID) })
	ctx := agent.WithRunInfo(intercept.WithConvID(t.Context(), conv.ID), agent.RunInfo{TaskID: taskID, ExplorationID: task.ExpID})
	list := expertCredentialToolMap(s)["list_credentials"]
	callExpertCredentialTool(t, list, ctx, `{}`, true)
	if err := s.linkTriggeredTaskConversation(t.Context(), conv, taskID); err != nil {
		t.Fatal(err)
	}
	callExpertCredentialTool(t, list, ctx, `{}`, false)
	if _, err := s.m.pg.Exec(`UPDATE conversations SET agent_key='planner' WHERE id=$1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	callExpertCredentialTool(t, list, ctx, `{}`, true)
	if _, err := s.m.pg.Exec(`UPDATE conversations SET agent_key='worker' WHERE id=$1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	wrongRun := agent.WithRunInfo(ctx, agent.RunInfo{TaskID: taskID, ExplorationID: task.ExpID + 1})
	callExpertCredentialTool(t, list, wrongRun, `{}`, true)
	s.engine.deleting.Store(task.ID, true)
	callExpertCredentialTool(t, list, ctx, `{}`, true)
	s.engine.deleting.Delete(task.ID)
	if err := s.m.pg.SetPaused(taskID, true); err != nil {
		t.Fatal(err)
	}
	callExpertCredentialTool(t, list, ctx, `{}`, true)
	plainTask := agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: taskID})
	callExpertCredentialTool(t, list, plainTask, `{}`, true)
}

func TestExpertToolInputRejectsUndeclaredFieldsAndMultipleDocuments(t *testing.T) {
	for _, raw := range []string{`{"secret":"private-value","unexpected":true}`, `{} {}`, `null`, `[]`, `"private-value"`, `{"limit":1.5}`} {
		var input struct {
			Limit int `json:"limit"`
		}
		if err := decodeExpertToolInput(json.RawMessage(raw), &input); err == nil || strings.Contains(err.Error(), "private-value") {
			t.Fatal("unsafe or accepted input diagnostic", raw, err)
		}
	}
}
