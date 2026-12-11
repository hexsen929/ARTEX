package agent

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

type toolInputGuardFixture struct {
	events []llm.StreamEvent
	err    error
}

func (p *toolInputGuardFixture) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		for _, event := range p.events {
			if !yield(event, nil) {
				return
			}
		}
		if p.err != nil {
			yield(llm.StreamEvent{}, p.err)
		}
	}
}

func (p *toolInputGuardFixture) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return llm.Message{}, "", llm.Usage{}, errors.New("unexpected Complete")
}

func TestToolInputGuardRejectsTruncatedAddIntentWithoutDispatchingIt(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEThinkingDelta, Text: "planning"},
		{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "add_intent"},
		{Type: llm.SEToolInputJSON, Text: "{\"summary\":\"direction that never"},
		{Type: llm.SEMessageDelta, StopReason: "tool_calls"},
		{Type: llm.SEMessageStop},
	}}
	var got []llm.StreamEvent
	var gotErr error
	for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(
		t.Context(),
		llm.CompletionRequest{},
	) {
		if err != nil {
			gotErr = err
			break
		}
		got = append(got, event)
	}
	if !IsMalformedToolInputError(gotErr) {
		t.Fatalf("error=%v, want MalformedToolInputError", gotErr)
	}
	if len(got) != 1 || got[0].Type != llm.SEThinkingDelta {
		t.Fatalf("the invalid tool call or its stop event escaped the guard: %+v", got)
	}
}

func TestToolInputGuardDoesNotExposeArgumentsUntilToolStreamCompletes(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "add_intent"},
		{Type: llm.SEToolInputJSON, Text: "{\"summary\":\"direction that never"},
	}}
	provider := &toolInputGuardProvider{inner: fixture}
	var sawToolUse bool
	var gotErr error
	for event, err := range provider.Stream(t.Context(), llm.CompletionRequest{}) {
		if err != nil {
			gotErr = err
			break
		}
		sawToolUse = sawToolUse || event.Type == llm.SEToolUseStart
	}
	if !IsMalformedToolInputError(gotErr) || sawToolUse {
		t.Fatalf("tool_use=%v err=%v; incomplete arguments must be rejected before dispatch", sawToolUse, gotErr)
	}
}

func TestToolInputGuardAcceptsSingleAndBatchCalls(t *testing.T) {
	for _, raw := range []string{
		"{\"summary\":\"single direction\"}",
		"{\"summary\":\"two directions\",\"intents\":[{\"summary\":\"first\"},{\"summary\":\"second\"}]}",
		"{\"intents\":[{\"summary\":\"first\"},{\"summary\":\"second\"}]}",
	} {
		t.Run(raw, func(t *testing.T) {
			fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
				{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "add_intent"},
				{Type: llm.SEToolInputJSON, Text: raw},
				{Type: llm.SEMessageDelta, StopReason: "tool_calls"},
				{Type: llm.SEMessageStop},
			}}
			var got []llm.StreamEvent
			var gotErr error
			for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(t.Context(), llm.CompletionRequest{}) {
				if err != nil {
					gotErr = err
					break
				}
				got = append(got, event)
			}
			if gotErr != nil {
				t.Fatalf("valid tool call rejected: %v", gotErr)
			}
			if len(got) != len(fixture.events) {
				t.Fatalf("events=%+v", got)
			}
			var input map[string]any
			if err := json.Unmarshal([]byte(raw), &input); err != nil || len(input) == 0 {
				t.Fatalf("invalid test fixture: %v", err)
			}
		})
	}
}

func TestToolInputGuardMatchesInterleavedOpenAIToolArgumentsByIndex(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEToolUseStart, ToolIndex: 0, ToolID: "call-0", ToolName: "add_intent"},
		{Type: llm.SEToolUseStart, ToolIndex: 1, ToolID: "call-1", ToolName: "add_intent"},
		{Type: llm.SEToolInputJSON, ToolIndex: 0, Text: "{\"summary\":\"first\"}"},
		{Type: llm.SEToolInputJSON, ToolIndex: 1, Text: "{\"summary\":\"second\"}"},
		{Type: llm.SEMessageDelta, StopReason: "tool_calls"},
		{Type: llm.SEMessageStop},
	}}
	var got []llm.StreamEvent
	var gotErr error
	for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(t.Context(), llm.CompletionRequest{}) {
		if err != nil {
			gotErr = err
			break
		}
		got = append(got, event)
	}
	if gotErr != nil {
		t.Fatalf("valid interleaved tool calls rejected: %v", gotErr)
	}
	if len(got) != len(fixture.events) {
		t.Fatalf("events=%+v", got)
	}
}

func TestToolInputGuardRejectsIncompleteAndEmptyAddIntent(t *testing.T) {
	for _, input := range []string{"", "{}", "{\"summary\":\"   \"}", "{\"summary\":\"batch\",\"intents\":[]}"} {
		if err := validateToolInput("add_intent", []byte(input)); !IsMalformedToolInputError(err) {
			t.Errorf("validateToolInput(%q) = %v, want MalformedToolInputError", input, err)
		}
	}
	if err := validateToolInput("Bash", []byte("{\"command\":\"true\"}")); err != nil {
		t.Fatalf("unrelated tool input was rejected: %v", err)
	}
}
