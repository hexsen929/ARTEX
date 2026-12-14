package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"reflect"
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

type toolInputGuardCompleteFixture struct {
	message llm.Message
	stop    string
	usage   llm.Usage
	err     error
}

func (p toolInputGuardCompleteFixture) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(func(llm.StreamEvent, error) bool) {}
}

func (p toolInputGuardCompleteFixture) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return p.message, p.stop, p.usage, p.err
}

func TestToolInputGuardReturnsSafeEmptyArgumentsForModelCorrection(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEThinkingDelta, Text: "planning"},
		{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "add_intent"},
		{Type: llm.SEToolInputJSON, Text: "{\"summary\":\"direction that never"},
		{Type: llm.SEMessageDelta, StopReason: "tool_calls"},
		{Type: llm.SEMessageStop},
	}}
	var got []llm.StreamEvent
	for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(
		t.Context(),
		llm.CompletionRequest{},
	) {
		if err != nil {
			t.Fatalf("safe empty-argument fallback should reach the normal tool validator: %v", err)
		}
		got = append(got, event)
	}
	if len(got) != len(fixture.events) || got[0].Type != llm.SEThinkingDelta ||
		got[1].Type != llm.SEToolUseStart || got[1].ToolName != "add_intent" ||
		got[2].Type != llm.SEToolInputJSON || got[2].Text != `{}` {
		t.Fatalf("the malformed call was not safely reduced to an empty tool input: %+v", got)
	}
}

func TestToolInputGuardDoesNotExposeArgumentsUntilToolStreamCompletes(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "fixture_optional"},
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

func TestToolInputGuardBlocksMalformedArgumentsWhenEmptyObjectCouldExecute(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "fixture_optional"},
		{Type: llm.SEToolInputJSON, Text: `{"optional":"truncated`},
		{Type: llm.SEMessageDelta, StopReason: "tool_calls"},
		{Type: llm.SEMessageStop},
	}}
	request := llm.CompletionRequest{Tools: []llm.ToolSchema{{
		Name:        "fixture_optional",
		InputSchema: map[string]any{"type": "object"},
	}}}
	var got []llm.StreamEvent
	var gotErr error
	for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(t.Context(), request) {
		if err != nil {
			gotErr = err
			break
		}
		got = append(got, event)
	}
	if !IsMalformedToolInputError(gotErr) || len(got) != 0 {
		t.Fatalf("events=%+v error=%v; an empty object that could execute must stay blocked", got, gotErr)
	}
}

func TestToolInputGuardUsesSchemaRejectionAsSafeRepairPath(t *testing.T) {
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEToolUseStart, ToolID: "call-1", ToolName: "Bash"},
		{Type: llm.SEToolInputJSON, Text: `{"command":"unfinished`},
		{Type: llm.SEMessageDelta, StopReason: "tool_calls"},
		{Type: llm.SEMessageStop},
	}}
	request := llm.CompletionRequest{Tools: []llm.ToolSchema{{
		Name:        "Bash",
		InputSchema: map[string]any{"type": "object", "required": []any{"command"}},
	}}}
	var got []llm.StreamEvent
	for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(t.Context(), request) {
		if err != nil {
			t.Fatalf("required-field validation should return a recoverable tool input: %v", err)
		}
		got = append(got, event)
	}
	if len(got) != 4 || got[0].Type != llm.SEToolUseStart || got[1].Type != llm.SEToolInputJSON || got[1].Text != `{}` {
		t.Fatalf("malformed arguments were not safely replaced: %+v", got)
	}
}

func TestToolInputGuardPreservesCompletedResponsesArgumentsWithoutMessageStop(t *testing.T) {
	// Norma's OpenAI Responses adapter represents response.completed as a
	// message_delta (stop_reason=end_turn) and does not emit message_stop. That
	// is a successful completed response, not a truncated stream.
	fixture := &toolInputGuardFixture{events: []llm.StreamEvent{
		{Type: llm.SEToolUseStart, ToolID: "skill-1", ToolName: "Skill"},
		{Type: llm.SEToolInputJSON, Text: `{"name":"openai-intent-cleanup"}`},
		{Type: llm.SEToolUseStart, ToolID: "traffic-1", ToolName: "traffic_search"},
		{Type: llm.SEToolInputJSON, Text: `{"host":"www.runcrate.ai"}`},
		{Type: llm.SEToolUseStart, ToolID: "bash-1", ToolName: "Bash"},
		{Type: llm.SEToolInputJSON, Text: `{"command":"pwd"}`},
		{Type: llm.SEMessageDelta, StopReason: "end_turn"},
	}}
	request := llm.CompletionRequest{Tools: []llm.ToolSchema{
		{Name: "Skill", InputSchema: map[string]any{"type": "object", "required": []any{"name"}}},
		{Name: "traffic_search", InputSchema: map[string]any{"type": "object", "required": []any{"host"}}},
		{Name: "Bash", InputSchema: map[string]any{"type": "object", "required": []any{"command"}}},
	}}
	var got []llm.StreamEvent
	for event, err := range (&toolInputGuardProvider{inner: fixture}).Stream(t.Context(), request) {
		if err != nil {
			t.Fatalf("complete Responses call returned an error: %v", err)
		}
		got = append(got, event)
	}
	var names, arguments []string
	for _, event := range got {
		switch event.Type {
		case llm.SEToolUseStart:
			names = append(names, event.ToolName)
		case llm.SEToolInputJSON:
			arguments = append(arguments, event.Text)
		}
	}
	wantNames := []string{"Skill", "traffic_search", "Bash"}
	wantArguments := []string{`{"name":"openai-intent-cleanup"}`, `{"host":"www.runcrate.ai"}`, `{"command":"pwd"}`}
	if !reflect.DeepEqual(names, wantNames) || !reflect.DeepEqual(arguments, wantArguments) {
		t.Fatalf("tool names=%v arguments=%v, want %v / %v", names, arguments, wantNames, wantArguments)
	}
}

func TestOpenAIResponsesCompletedBatchArgumentsSurviveToolInputGuard(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" {
			t.Errorf("request path=%q, want /responses", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `event: response.output_item.added
data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"skill-1","name":"Skill","arguments":""}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"name\":\"openai-intent-cleanup\"}"}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","call_id":"traffic-1","name":"traffic_search","arguments":""}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\"host\":\"www.runcrate.ai\"}"}

event: response.output_item.added
data: {"type":"response.output_item.added","output_index":3,"item":{"type":"function_call","call_id":"bash-1","name":"Bash","arguments":""}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":3,"delta":"{\"command\":\"pwd\"}"}

event: response.completed
data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5,"input_tokens_details":{"cached_tokens":0}}}}

`)
	}))
	defer server.Close()

	provider, err := llm.NewProvider(llm.Config{Format: llm.FormatOpenAIResponses, BaseURL: server.URL, Model: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	provider = &toolInputGuardProvider{inner: provider}
	request := llm.CompletionRequest{Tools: []llm.ToolSchema{
		{Name: "Skill", InputSchema: map[string]any{"type": "object", "required": []any{"name"}}},
		{Name: "traffic_search", InputSchema: map[string]any{"type": "object", "required": []any{"host"}}},
		{Name: "Bash", InputSchema: map[string]any{"type": "object", "required": []any{"command"}}},
	}}
	var names, arguments []string
	var stop string
	for event, err := range provider.Stream(t.Context(), request) {
		if err != nil {
			t.Fatalf("Responses stream error: %v", err)
		}
		switch event.Type {
		case llm.SEToolUseStart:
			names = append(names, event.ToolName)
		case llm.SEToolInputJSON:
			arguments = append(arguments, event.Text)
		case llm.SEMessageDelta:
			stop = event.StopReason
		}
	}
	wantNames := []string{"Skill", "traffic_search", "Bash"}
	wantArguments := []string{`{"name":"openai-intent-cleanup"}`, `{"host":"www.runcrate.ai"}`, `{"command":"pwd"}`}
	if !reflect.DeepEqual(names, wantNames) || !reflect.DeepEqual(arguments, wantArguments) || stop != "end_turn" {
		t.Fatalf("tool names=%v arguments=%v stop=%q, want %v / %v / end_turn", names, arguments, stop, wantNames, wantArguments)
	}
}

func TestToolInputGuardCompleteReturnsSafeEmptyInputToHandler(t *testing.T) {
	inner := toolInputGuardCompleteFixture{
		message: llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{
			Type: llm.BlockToolUse, Name: "record_fact", Input: []byte(`{"facts":[`),
		}}},
		stop:  "tool_use",
		usage: llm.Usage{InputTokens: 7, OutputTokens: 2},
	}
	message, stop, usage, err := (&toolInputGuardProvider{inner: inner}).Complete(t.Context(), llm.CompletionRequest{})
	if err != nil || stop != "tool_use" || usage.InputTokens != 7 || len(message.Content) != 1 || string(message.Content[0].Input) != `{}` {
		t.Fatalf("message=%+v stop=%q usage=%+v err=%v", message, stop, usage, err)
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
