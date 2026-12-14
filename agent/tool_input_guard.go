package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/Autumn-27/norma/llm"
	normatool "github.com/Autumn-27/norma/tool"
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
		terminalSeen := false
		flush := func() bool {
			var current *streamToolInput
			startIndex := 0
			for _, event := range buffered {
				if event.Type == llm.SEToolUseStart {
					if indexed {
						current = byIndex[event.ToolIndex]
					} else if startIndex < len(calls) {
						// Non-indexed providers stream each tool's arguments directly
						// after its start event, so pair starts and calls in arrival order.
						current = calls[startIndex]
						startIndex++
					}
					if !yield(event, nil) {
						return false
					}
					if current != nil && current.repairInput {
						// The schema/handler checks above guarantee this placeholder
						// returns a tool error before any unsafe action can run.
						if !yield(llm.StreamEvent{Type: llm.SEToolInputJSON, ToolIndex: event.ToolIndex, Text: `{}`}, nil) {
							return false
						}
					}
					continue
				}
				if event.Type == llm.SEToolInputJSON {
					call := current
					if indexed {
						call = byIndex[event.ToolIndex]
					}
					if call != nil && call.repairInput {
						continue // the empty object above replaces every partial delta
					}
				}
				if !yield(event, nil) {
					return false
				}
			}
			buffered = nil
			calls = nil
			current = nil
			byIndex = map[int]*streamToolInput{}
			indexed = false
			terminalSeen = false
			return true
		}

		for event, err := range p.inner.Stream(ctx, req) {
			if err != nil {
				if len(calls) > 0 {
					if terminalSeen {
						if inputErr := prepareToolInputs(calls, req.Tools); inputErr != nil {
							yield(llm.StreamEvent{}, inputErr)
							return
						}
						buffered = appendToolTurnEnd(buffered)
						flush()
						return
					}
					if prepareInterruptedToolInputs(calls, req.Tools) {
						buffered = appendToolTurnEnd(buffered)
						flush()
						return
					}
					err = &MalformedToolInputError{
						ToolName: calls[0].name,
						Reason:   "the stream failed before the tool input was complete",
					}
				}
				// Unsafe or unknown tool inputs stay buffered and never reach the harness.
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
				terminalSeen = true
				if err := prepareToolInputs(calls, req.Tools); err != nil {
					yield(llm.StreamEvent{}, err)
					return
				}
				if !flush() {
					return
				}
			case llm.SEMessageDelta:
				if event.StopReason != "" {
					// Some adapters, including OpenAI Responses, signal a
					// completed message with message_delta and then end the
					// stream without a separate message_stop event.
					terminalSeen = true
					if err := prepareToolInputs(calls, req.Tools); err != nil {
						yield(llm.StreamEvent{}, err)
						return
					}
				}
			}
		}
		if len(calls) > 0 {
			if terminalSeen {
				if err := prepareToolInputs(calls, req.Tools); err != nil {
					yield(llm.StreamEvent{}, err)
					return
				}
				buffered = appendToolTurnEnd(buffered)
				flush()
				return
			}
			if prepareInterruptedToolInputs(calls, req.Tools) {
				buffered = appendToolTurnEnd(buffered)
				flush()
				return
			}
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
	for i, block := range message.Content {
		if block.Type == llm.BlockToolUse {
			if err := validateToolInput(block.Name, block.Input); err != nil {
				if !canSafelyRepairToolInput(block.Name, req.Tools) {
					return llm.Message{}, stop, usage, err
				}
				message.Content[i].Input = json.RawMessage(`{}`)
			}
		}
	}
	return message, stop, usage, nil
}

type streamToolInput struct {
	name        string
	args        strings.Builder
	repairInput bool
}

// prepareToolInputs validates the complete calls in a response. A malformed
// call may be sent to the normal harness validator as an empty object only when
// that object is guaranteed to be rejected before execution, or when the tool's
// own handler is known to reject an empty input without writing anything.
// The resulting tool error is fed back to the model so it can repair the call.
func prepareToolInputs(calls []*streamToolInput, schemas []llm.ToolSchema) error {
	for _, call := range calls {
		if call.repairInput {
			continue
		}
		if err := validateToolInput(call.name, []byte(call.args.String())); err != nil {
			if !canSafelyRepairToolInput(call.name, schemas) {
				return err
			}
			call.repairInput = true
		}
	}
	return nil
}

// Interrupted responses must not dispatch even otherwise-valid sibling calls:
// the provider may have cut off a parallel tool batch. Replace every call only
// when the empty-object fallback is safe for all of them.
func prepareInterruptedToolInputs(calls []*streamToolInput, schemas []llm.ToolSchema) bool {
	for _, call := range calls {
		if !canSafelyRepairToolInput(call.name, schemas) {
			return false
		}
	}
	for _, call := range calls {
		call.repairInput = true
	}
	return true
}

func canSafelyRepairToolInput(name string, schemas []llm.ToolSchema) bool {
	// These handlers validate an empty object themselves and return an error
	// before writing anything. Keep the guard conservative for other raw-input
	// tools, whose empty-object behavior may have side effects.
	if name == "record_fact" || name == "add_intent" {
		return true
	}
	for _, schema := range schemas {
		if schema.Name == name {
			return normatool.ValidateInput(schema.InputSchema, json.RawMessage(`{}`)) != nil
		}
	}
	return false
}

func appendToolTurnEnd(events []llm.StreamEvent) []llm.StreamEvent {
	hasStopReason, hasMessageStop := false, false
	for _, event := range events {
		if event.Type == llm.SEMessageDelta && event.StopReason != "" {
			hasStopReason = true
		}
		if event.Type == llm.SEMessageStop {
			hasMessageStop = true
		}
	}
	if !hasStopReason {
		events = append(events, llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "tool_use"})
	}
	if !hasMessageStop {
		events = append(events, llm.StreamEvent{Type: llm.SEMessageStop})
	}
	return events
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
