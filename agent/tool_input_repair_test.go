package agent

import (
	"context"
	"encoding/json"
	"iter"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

type recordFactRepairProvider struct {
	calls         int
	toolErrorSeen bool
}

func (p *recordFactRepairProvider) Stream(_ context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.calls++
		switch p.calls {
		case 1:
			if !yield(llm.StreamEvent{Type: llm.SEToolUseStart, ToolID: "bad-fact", ToolName: "record_fact"}, nil) {
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEToolInputJSON, Text: `{"facts":[{"summary":"unfinished`}, nil) {
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "tool_use"}, nil) {
				return
			}
			yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
		case 2:
			p.toolErrorSeen = hasErrorToolResult(req.Messages, "no facts were written")
			if !p.toolErrorSeen {
				yield(llm.StreamEvent{}, context.DeadlineExceeded)
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEToolUseStart, ToolID: "fixed-fact", ToolName: "record_fact"}, nil) {
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEToolInputJSON, Text: `{"facts":[{"summary":"recorded the verified result"}]}`}, nil) {
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "tool_use"}, nil) {
				return
			}
			yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
		default:
			if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "The verified result was recorded."}, nil) {
				return
			}
			if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil) {
				return
			}
			yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
		}
	}
}

func (p *recordFactRepairProvider) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{}, "", llm.Usage{}, context.Canceled
}

func hasErrorToolResult(messages []llm.Message, text string) bool {
	for _, message := range messages {
		for _, block := range message.Content {
			if block.Type == llm.BlockToolResult && block.IsError && strings.Contains(blocksText(block.Content), text) {
				return true
			}
		}
	}
	return false
}

func TestMalformedRecordFactBecomesToolErrorAndModelCanCorrectIt(t *testing.T) {
	provider := &recordFactRepairProvider{}
	var emptyCalls, writes int
	fact := tool.Build(tool.Spec{
		Name:        "record_fact",
		Description: "Record an exploration fact.",
		Schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"facts": map[string]any{"type": "array"}},
			"required":   []any{"facts"},
		},
		RawInput: true,
		Run: func(_ context.Context, input json.RawMessage, _ *tool.ToolContext) (tool.Result, error) {
			if string(input) == `{}` {
				emptyCalls++
				return tool.Errorf("invalid record_fact input: no facts were written"), nil
			}
			type factBatch struct {
				Facts []struct {
					Summary string `json:"summary"`
				} `json:"facts"`
			}
			var batch factBatch
			if err := json.Unmarshal(input, &batch); err != nil || len(batch.Facts) != 1 || batch.Facts[0].Summary == "" {
				return tool.Errorf("invalid record_fact input: no facts were written"), nil
			}
			writes++
			return tool.Text("fact recorded"), nil
		},
	})

	text, reason, err := captureRun(t.Context(), agentcore.Options{
		Provider:               &toolInputGuardProvider{inner: provider},
		Tools:                  []tool.CoreTool{fact},
		PermissionMode:         permission.ModeBypass,
		WorkingDir:             t.TempDir(),
		MaxTurns:               4,
		DisableBackgroundTasks: true,
	}, "Record the result of the exploration", nil)
	if err != nil || reason != harness.ReasonCompleted || text != "The verified result was recorded." {
		t.Fatalf("text=%q reason=%s err=%v", text, reason, err)
	}
	if provider.calls != 3 || !provider.toolErrorSeen || emptyCalls != 1 || writes != 1 {
		t.Fatalf("provider_calls=%d saw_tool_error=%v empty_calls=%d writes=%d", provider.calls, provider.toolErrorSeen, emptyCalls, writes)
	}
}
