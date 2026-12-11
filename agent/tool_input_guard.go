package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/Autumn-27/norma/llm"
)

// MalformedToolInputError marks a response whose streamed tool arguments were
// incomplete or violated the add_intent input contract. The provider wrapper
// withholds every tool block in that response, so retrying cannot repeat a tool
// side effect.
type MalformedToolInputError struct {
	ToolName string
	Reason   string
}

func (e *MalformedToolInputError) Error() string {
	return fmt.Sprintf("model returned incomplete arguments for tool %q (%s); the tool was not run", e.ToolName, e.Reason)
}

func IsMalformedToolInputError(err error) bool {
	var target *MalformedToolInputError
	return errors.As(err, &target)
}

type toolInputGuardProvider struct {
	inner llm.Provider
}

func (p *toolInputGuardProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		var buffered []llm.StreamEvent
		var calls []*streamToolInput
		var current *streamToolInput
		byIndex := map[int]*streamToolInput{}
		indexed := false
		flush := func() bool {
			for _, event := range buffered {
				if !yield(event, nil) {
					return false
				}
			}
			buffered = nil
			calls = nil
			current = nil
			byIndex = map[int]*streamToolInput{}
			indexed = false
			return true
		}

		for event, err := range p.inner.Stream(ctx, req) {
			if err != nil {
				if len(calls) > 0 {
					err = &MalformedToolInputError{
						ToolName: calls[0].name,
						Reason:   "the stream failed before the tool input was complete",
					}
				}
				// Do not flush a partial tool call on transport/provider failure.
				yield(llm.StreamEvent{}, err)
				return
			}
			if event.Type == llm.SEToolUseStart {
				if event.ToolIndex != 0 {
					indexed = true
				}
				call := &streamToolInput{name: event.ToolName}
				calls = append(calls, call)
				byIndex[event.ToolIndex] = call
				current = call
				buffered = append(buffered, event)
				continue
			}
			if len(calls) == 0 {
				if !yield(event, nil) {
					return
				}
				continue
			}

			buffered = append(buffered, event)
			switch event.Type {
			case llm.SEToolInputJSON:
				call := current
				if indexed {
					call = byIndex[event.ToolIndex]
				}
				if call != nil {
					call.args.WriteString(event.Text)
				}
			case llm.SEMessageStop:
				for _, call := range calls {
					if err := validateToolInput(call.name, []byte(call.args.String())); err != nil {
						yield(llm.StreamEvent{}, err)
						return
					}
				}
				if !flush() {
					return
				}
			case llm.SEMessageDelta:
				if event.StopReason == "tool_use" || event.StopReason == "tool_calls" {
					for _, call := range calls {
						if err := validateToolInput(call.name, []byte(call.args.String())); err != nil {
							yield(llm.StreamEvent{}, err)
							return
						}
					}
				}
			}
		}
		if len(calls) > 0 {
			yield(llm.StreamEvent{}, &MalformedToolInputError{
				ToolName: calls[0].name,
				Reason:   "the response ended before the tool input was complete",
			})
		}
	}
}

func (p *toolInputGuardProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	message, stop, usage, err := p.inner.Complete(ctx, req)
	if err != nil {
		return message, stop, usage, err
	}
	for _, block := range message.Content {
		if block.Type == llm.BlockToolUse {
			if err := validateToolInput(block.Name, block.Input); err != nil {
				return llm.Message{}, stop, usage, err
			}
		}
	}
	return message, stop, usage, nil
}

type streamToolInput struct {
	name string
	args strings.Builder
}

func validateToolInput(name string, raw []byte) error {
	if !json.Valid(raw) {
		return &MalformedToolInputError{ToolName: name, Reason: "the provider ended the JSON arguments mid-object"}
	}
	if name != "add_intent" {
		return nil
	}
	var input map[string]json.RawMessage
	if err := json.Unmarshal(raw, &input); err != nil || input == nil {
		return &MalformedToolInputError{ToolName: name, Reason: "expected a JSON object"}
	}
	batch, exists := input["intents"]
	if !exists {
		var summary string
		if err := json.Unmarshal(input["summary"], &summary); err != nil || strings.TrimSpace(summary) == "" {
			return &MalformedToolInputError{ToolName: name, Reason: "a non-empty top-level summary is required"}
		}
		return nil
	}
	if summaryJSON, hasSummary := input["summary"]; hasSummary {
		var summary string
		if err := json.Unmarshal(summaryJSON, &summary); err != nil || strings.TrimSpace(summary) == "" {
			return &MalformedToolInputError{ToolName: name, Reason: "top-level batch summary must not be empty when provided"}
		}
	}
	var items []json.RawMessage
	if err := json.Unmarshal(batch, &items); err != nil || len(items) == 0 {
		return &MalformedToolInputError{ToolName: name, Reason: "intents must be a non-empty array"}
	}
	for i, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil || fields == nil {
			return &MalformedToolInputError{ToolName: name, Reason: fmt.Sprintf("batch item %d must be an object", i)}
		}
		var itemSummary string
		if err := json.Unmarshal(fields["summary"], &itemSummary); err != nil || strings.TrimSpace(itemSummary) == "" {
			return &MalformedToolInputError{ToolName: name, Reason: fmt.Sprintf("batch item %d requires a non-empty summary", i)}
		}
	}
	return nil
}
