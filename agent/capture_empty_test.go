package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/llmrec"
)

type emptyCaptureHooks struct{ calls int }

func (*emptyCaptureHooks) PreToolUse(context.Context, string, []byte) (bool, string, []byte) {
	return false, "", nil
}
func (*emptyCaptureHooks) PostToolUse(context.Context, string, []byte, []byte, bool) {}
func (h *emptyCaptureHooks) Stop(context.Context, []llm.Message) (bool, []string, string) {
	h.calls++
	return false, []string{"Provide a visible conclusion."}, ""
}

func TestCaptureRunRejectsEmptyCompletionAfterStopHook(t *testing.T) {
	calls := 0
	provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
		calls++
		yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil)
	}}
	hooks := &emptyCaptureHooks{}
	_, reason, err := captureRun(t.Context(), agentcore.Options{Provider: provider, Tools: []tool.CoreTool{}, DisableBackgroundTasks: true, Hooks: hooks, WorkingDir: t.TempDir()}, "Reply OK", nil)
	if reason != harness.ReasonModelError || !errors.Is(err, ErrEmptyAgentResult) || calls != 2 || hooks.calls != 1 {
		t.Fatalf("reason=%s error=%v model_calls=%d hook_calls=%d", reason, err, calls, hooks.calls)
	}
}

func TestCaptureRunRejectsEmptyCompletion(t *testing.T) {
	cases := []struct {
		name, stop string
		events     []llm.StreamEvent
		wantReason harness.TerminalReason
		wantErr    error
	}{
		{"empty", "end_turn", nil, harness.ReasonModelError, ErrEmptyAgentResult},
		{"thinking_only", "end_turn", []llm.StreamEvent{{Type: llm.SEThinkingDelta, Text: "thinking"}}, harness.ReasonModelError, ErrEmptyAgentResult},
		{"whitespace", "end_turn", []llm.StreamEvent{{Type: llm.SETextDelta, Text: " \n "}}, harness.ReasonModelError, ErrEmptyAgentResult},
		{"refusal", "refusal", nil, harness.ReasonCompleted, ErrProviderRefusal},
		{"content_filter", "content_filter", nil, harness.ReasonCompleted, ErrProviderRefusal},
		{"visible_text", "end_turn", []llm.StreamEvent{{Type: llm.SETextDelta, Text: "OK"}}, harness.ReasonCompleted, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
				for _, ev := range tc.events {
					if !yield(ev, nil) {
						return
					}
				}
				yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: tc.stop}, nil)
			}}
			var activities []db.Activity
			_, reason, err := captureRun(t.Context(), agentcore.Options{
				Provider: llmrec.Wrap(provider, nil, "fixture", "fixture", "", "", func() bool { return false }),
				Tools:    []tool.CoreTool{}, DisableBackgroundTasks: true, WorkingDir: t.TempDir(),
			}, "Reply OK", func(a db.Activity) { activities = append(activities, a) })
			if reason != tc.wantReason || !errors.Is(err, tc.wantErr) {
				t.Fatalf("reason=%s error=%v, want reason=%s error=%v", reason, err, tc.wantReason, tc.wantErr)
			}
			if len(activities) == 0 || activities[len(activities)-1].Kind != "result" || activities[len(activities)-1].IsError != (tc.wantErr != nil) {
				t.Fatalf("incorrect terminal activity: %+v", activities)
			}
		})
	}
}

func TestCaptureRunAllowsToolWorkWithoutFinalSummary(t *testing.T) {
	calls := 0
	provider := captureUsageProvider{stream: func(_ context.Context, yield func(llm.StreamEvent, error) bool) {
		calls++
		if calls == 1 {
			if !yield(llm.StreamEvent{Type: llm.SEToolUseStart, ToolID: "fixture-1", ToolName: "fixture_echo"}, nil) {
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEToolInputJSON, Text: `{}`}, nil) {
				return
			}
		}
		yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil)
	}}
	executed := 0
	echo := tool.Build(tool.Spec{Name: "fixture_echo", Schema: map[string]any{"type": "object"}, Run: func(context.Context, json.RawMessage, *tool.ToolContext) (tool.Result, error) {
		executed++
		return tool.Text("OK"), nil
	}})
	_, reason, err := captureRun(t.Context(), agentcore.Options{Provider: provider, Tools: []tool.CoreTool{echo}, DisableBackgroundTasks: true, PermissionMode: permission.ModeBypass, WorkingDir: t.TempDir()}, "Run the fixture", nil)
	if err != nil || reason != harness.ReasonCompleted || executed != 1 || calls != 2 {
		t.Fatalf("reason=%s error=%v executed=%d calls=%d", reason, err, executed, calls)
	}
}
