package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/guard"
)

func TestCaptureRejectsProtectedToolInputBeforePersistingActivity(t *testing.T) {
	const secret = "synthetic-capture-platform-key-8229"
	eg := guard.NewEgressGuard()
	eg.AddFingerprint("api_key", secret)
	ctx := guard.WithEgressProtection(context.Background(), eg)
	g := guard.New()
	g.SetEgress(eg)
	turn, executions := 0, 0
	provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
		turn++
		events := []llm.StreamEvent{{Type: llm.SETextDelta, Text: "complete"}, {Type: llm.SEMessageDelta, StopReason: "end_turn"}}
		if turn == 1 {
			events = []llm.StreamEvent{{Type: llm.SEToolUseStart, ToolID: "protected-call", ToolName: "ProtectedProbe"}, {Type: llm.SEToolInputJSON, Text: `{"value":"` + secret + `"}`}, {Type: llm.SEMessageDelta, StopReason: "tool_use"}}
		}
		for _, event := range events {
			if !yield(event, nil) {
				return
			}
		}
	}}
	probe := tool.Build(tool.Spec{Name: "ProtectedProbe", Schema: map[string]any{"type": "object", "properties": map[string]any{"value": map[string]any{"type": "string"}}}, Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
		executions++
		return tool.Text("should not execute"), nil
	}})
	activities := []db.Activity{}
	_, _, err := captureRun(ctx, agentcore.Options{Provider: provider, Tools: []tool.CoreTool{probe}, Hooks: g.Hooks(), PermissionMode: permission.ModeBypass, WorkingDir: t.TempDir(), MaxTurns: 2}, "synthetic test", func(a db.Activity) { activities = append(activities, a) })
	if err != nil {
		t.Fatal(err)
	}
	if executions != 0 {
		t.Fatal("protected tool executed")
	}
	raw, _ := json.Marshal(activities)
	if strings.Contains(string(raw), secret) {
		t.Fatal("capture persisted protected input")
	}
	found := false
	for _, a := range activities {
		if a.Kind == "tool_use" {
			found = true
			if !strings.Contains(a.Detail, "platform_input_redacted") {
				t.Fatal(a.Detail)
			}
		}
	}
	if !found {
		t.Fatal("no tool activity was captured")
	}
}
func TestCaptureSanitizesProviderErrorAndPreservesCause(t *testing.T) {
	const secret = "synthetic-provider-error-platform-key-2338"
	eg := guard.NewEgressGuard()
	eg.AddFingerprint("api_key", secret)
	ctx := guard.WithEgressProtection(context.Background(), eg)
	cause := errors.New("upstream echoed " + secret)
	provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) { yield(llm.StreamEvent{}, cause) }}
	activities := []db.Activity{}
	_, _, err := captureRun(ctx, agentcore.Options{Provider: provider, MaxTurns: 1}, "synthetic test", func(a db.Activity) { activities = append(activities, a) })
	if !errors.Is(err, cause) || strings.Contains(err.Error(), secret) {
		t.Fatal("error cause/privacy lost")
	}
	raw, _ := json.Marshal(activities)
	if strings.Contains(string(raw), secret) {
		t.Fatal("provider error persisted secret")
	}
}
