package agent

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/agent/chainskel"
)

func chainIntentSchema(schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	properties["chain_tags"] = map[string]any{
		"type": "array", "maxItems": chainskel.MaxTagsPerIntent, "uniqueItems": true,
		"description": "Optional primary methodology categories (one or two). The worker receives their decision skeletons automatically; omit to infer them from this intent's summary.",
		"items":       map[string]any{"type": "string", "enum": chainskel.Categories},
	}
	itemProperties := make(map[string]any, len(properties)-1)
	for key, value := range properties {
		if key != "intents" {
			itemProperties[key] = value
		}
	}
	batch, _ := properties["intents"].(map[string]any)
	batch["items"] = map[string]any{"type": "object", "properties": itemProperties, "required": []string{"summary"}}
	return schema
}

type intentStuckContextKey struct{}

// WithIntentStuckDetector lets the engine keep one detector outside its model
// retry loop. Quotas and cooldowns then survive transport retries of the same
// intent. A worker invoked directly creates its own run-local detector.
func WithIntentStuckDetector(ctx context.Context, detector *StuckDetector) context.Context {
	return context.WithValue(ctx, intentStuckContextKey{}, detector)
}

type chainHooks struct {
	inner    harness.HookRunner
	detector *StuckDetector
	onStuck  func(StuckEvent, string)
}

func intentStuckHooks(ctx context.Context, inner harness.HookRunner, payload json.RawMessage, onStuck func(StuckEvent, string)) harness.HookRunner {
	detector, _ := ctx.Value(intentStuckContextKey{}).(*StuckDetector)
	if detector == nil {
		detector = NewStuckDetector(DefaultStuckConfig())
	}
	// Set once before the run's first hook; supplied detectors retain the same
	// immutable category hint across model retries of this intent.
	if detector.PivotHint == "" {
		detector.PivotHint = chainskel.PivotHintsForIntent(payload, 2)
	}
	return &chainHooks{inner: inner, detector: detector, onStuck: onStuck}
}

func (h *chainHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if message, ok := h.detector.Drain(); ok {
		return true, message, nil
	}
	if h.inner != nil {
		return h.inner.PreToolUse(ctx, name, input)
	}
	return false, "", nil
}

func (h *chainHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
	// A successful graph write is actual progress, even if its receipt is the
	// same short text. A deliberate sleep is not an external observation.
	if !isErr && chainProgressTool(name) {
		h.detector.Progress()
		return
	}
	if strings.EqualFold(name, "Sleep") {
		return
	}
	if event := h.detector.Observe(name, string(result), isErr); event != nil && h.onStuck != nil {
		message := StuckIntervention(*event)
		if h.detector.PivotHint != "" {
			message += "\n" + h.detector.PivotHint
		}
		h.onStuck(*event, message)
	}
}

func chainProgressTool(name string) bool {
	switch name {
	case "record_fact", "confirm_fact", "insert_assets", "report_finding", "add_hint", "add_task_hint", "record_finding_check_result":
		return true
	}
	return false
}

func (h *chainHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	if h.inner != nil {
		return h.inner.Stop(ctx, messages)
	}
	return false, nil, ""
}
