package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/db"
)

func TestCapturedCredentialInputMasksOnlyCredentialFieldsWithoutMutatingInput(t *testing.T) {
	const raw = `{"kind":"token","domain":"fixture.example","secret":"synthetic-capture-secret","SECRET":"synthetic-case-secret","username":"synthetic-capture-user","note":"synthetic-capture-note","source_session_id":42}`
	input := json.RawMessage(raw)
	safe := safeCapturedToolInput(t.Context(), "add_credential", input)
	if string(input) != raw || !json.Valid(safe) {
		t.Fatal("input was mutated or redacted snapshot is not JSON")
	}
	for _, value := range []string{"synthetic-capture-secret", "synthetic-case-secret", "synthetic-capture-user", "synthetic-capture-note"} {
		if bytes.Contains(safe, []byte(value)) {
			t.Fatal("credential snapshot retained a sensitive field", value)
		}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(safe, &fields); err != nil || string(fields["kind"]) != `"token"` || string(fields["domain"]) != `"fixture.example"` || string(fields["source_session_id"]) != "42" {
		t.Fatal("redaction changed non-sensitive metadata", string(safe), err)
	}
	if got := safeCapturedToolInput(t.Context(), "unrelated_fixture", input); string(got) != raw {
		t.Fatal("redaction changed an unrelated tool input")
	}
	for _, invalid := range []string{`{"secret":"synthetic-capture-secret"`, `null`, `"synthetic-capture-secret"`} {
		got := safeCapturedToolInput(t.Context(), "add_credential", json.RawMessage(invalid))
		if !json.Valid(got) || bytes.Contains(got, []byte("synthetic-capture-secret")) {
			t.Fatal("invalid credential input leaked into capture", string(got))
		}
	}
	wrapped := json.RawMessage(`{"tool_name":"add_credential","params":` + raw + `,"Params":{"Secret":"synthetic-second-param-secret"}}`)
	got := safeCapturedToolInput(t.Context(), "ExecuteExtraTool", wrapped)
	if bytes.Contains(got, []byte("synthetic-")) || !json.Valid(got) {
		t.Fatal("deferred credential call leaked a case variant", string(got))
	}
}

func TestCaptureMasksCredentialActivityButDispatchesOriginalToolArguments(t *testing.T) {
	const raw = `{"secret":"synthetic-dispatch-secret","username":"synthetic-dispatch-user","note":"synthetic-dispatch-note","kind":"token"}`
	turn, executions := 0, 0
	provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
		turn++
		events := []llm.StreamEvent{{Type: llm.SETextDelta, Text: "fixture complete"}, {Type: llm.SEMessageDelta, StopReason: "end_turn"}}
		if turn == 1 {
			events = []llm.StreamEvent{{Type: llm.SEToolUseStart, ToolID: "credential-capture-fixture", ToolName: "add_credential"}, {Type: llm.SEToolInputJSON, Text: raw}, {Type: llm.SEMessageDelta, StopReason: "tool_use"}}
		}
		for _, event := range events {
			if !yield(event, nil) {
				return
			}
		}
	}}
	probe := tool.Build(tool.Spec{Name: "add_credential", Schema: map[string]any{"type": "object", "properties": map[string]any{
		"secret": map[string]any{"type": "string"}, "username": map[string]any{"type": "string"}, "note": map[string]any{"type": "string"}, "kind": map[string]any{"type": "string"},
	}}, Run: func(_ context.Context, input json.RawMessage, _ *tool.ToolContext) (tool.Result, error) {
		executions++
		if string(input) != raw {
			t.Error("activity redaction changed the actual tool arguments")
		}
		return tool.Text(`{"id":1,"verified":false}`), nil
	}})
	var activities []db.Activity
	_, _, err := captureRun(t.Context(), agentcore.Options{Provider: provider, Tools: []tool.CoreTool{probe}, PermissionMode: permission.ModeBypass, WorkingDir: t.TempDir(), MaxTurns: 2}, "synthetic credential capture", func(activity db.Activity) { activities = append(activities, activity) })
	if err != nil || executions != 1 {
		t.Fatal("credential fixture did not execute once", executions, err)
	}
	recorded, err := json.Marshal(activities)
	if err != nil {
		t.Fatal(err)
	}
	for _, original := range []string{"synthetic-dispatch-secret", "synthetic-dispatch-user", "synthetic-dispatch-note"} {
		if strings.Contains(string(recorded), original) {
			t.Fatal("activity persisted credential input", original)
		}
	}
	found := false
	for _, activity := range activities {
		if activity.Kind == "tool_use" && activity.Tool == "add_credential" {
			found = true
			if !strings.Contains(activity.Detail, "[redacted]") || !json.Valid([]byte(activity.Detail)) {
				t.Fatal("tool activity lost its redacted JSON snapshot", activity.Detail)
			}
		}
	}
	if !found {
		t.Fatal("no credential tool activity captured")
	}
}
