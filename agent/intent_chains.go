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
	if summary, ok := properties["summary"].(map[string]any); ok {
		fixedSummary := cloneSchemaObject(summary)
		fixedSummary["description"] = appendDescription(
			summary["description"],
			"One non-empty sentence describing the exploration direction.",
		)
		itemProperties["summary"] = fixedSummary
	}
	batch, _ := properties["intents"].(map[string]any)
	batch["items"] = map[string]any{"type": "object", "properties": itemProperties, "required": []string{"summary"}}
	return RepairAddIntentSchema(schema)
}

// RepairAddIntentSchema preserves the editable catalog's descriptions and
// extensions while restoring the structural contract needed by add_intent:
// callers must submit one top-level summary and, for batch calls, a non-empty
// intents array whose items each carry a summary. The database tool catalog is
// first-insert-only, so this repair must also run on stored overrides.
func RepairAddIntentSchema(schema map[string]any, fallbacks ...map[string]any) map[string]any {
	if len(schema) == 0 {
		return schema
	}
	repaired := make(map[string]any, len(schema)+1)
	for key, value := range schema {
		repaired[key] = value
	}
	properties, _ := schema["properties"].(map[string]any)
	props := make(map[string]any, len(properties)+2)
	for key, value := range properties {
		props[key] = value
	}
	var fallbackProperties map[string]any
	if len(fallbacks) > 0 && fallbacks[0] != nil {
		fallbackProperties, _ = fallbacks[0]["properties"].(map[string]any)
	}
	for _, key := range []string{"summary", "intents"} {
		if _, ok := props[key]; !ok {
			if fallback, exists := fallbackProperties[key]; exists {
				props[key] = fallback
			}
		}
	}
	if summary, ok := props["summary"].(map[string]any); ok {
		fixedSummary := nonEmptyStringSchema(summary)
		fixedSummary["description"] = appendDescription(
			fixedSummary["description"],
			"Required for every call. For a batch, use this as the batch label.",
		)
		props["summary"] = fixedSummary
	}
	if batch, ok := props["intents"].(map[string]any); ok {
		fixedBatch := cloneSchemaObject(batch)
		fixedBatch["minItems"] = 1
		item, hasItemSchema := fixedBatch["items"].(map[string]any)
		if !hasItemSchema {
			if fallbackBatch, ok := fallbackProperties["intents"].(map[string]any); ok {
				if fallbackItem, ok := fallbackBatch["items"].(map[string]any); ok {
					item = fallbackItem
					hasItemSchema = true
				}
			}
		}
		if hasItemSchema {
			fixedItem := cloneSchemaObject(item)
			itemProps, _ := item["properties"].(map[string]any)
			fixedItemProps := make(map[string]any, len(itemProps)+1)
			for key, value := range itemProps {
				fixedItemProps[key] = value
			}
			if summary, ok := fixedItemProps["summary"].(map[string]any); ok {
				fixedItemProps["summary"] = nonEmptyStringSchema(summary)
			} else if fallbackBatch, ok := fallbackProperties["intents"].(map[string]any); ok {
				if fallbackItem, ok := fallbackBatch["items"].(map[string]any); ok {
					if fallbackSummary, exists := fallbackItem["properties"].(map[string]any)["summary"]; exists {
						if schema, ok := fallbackSummary.(map[string]any); ok {
							fixedItemProps["summary"] = nonEmptyStringSchema(schema)
						}
					}
				}
			}
			fixedItem["properties"] = fixedItemProps
			required := stringList(fixedItem["required"])
			if !containsString(required, "summary") {
				required = append(required, "summary")
			}
			fixedItem["required"] = jsonStringArray(required)
			fixedBatch["items"] = fixedItem
		}
		props["intents"] = fixedBatch
	}
	repaired["properties"] = props
	required := stringList(repaired["required"])
	if !containsString(required, "summary") {
		required = append(required, "summary")
	}
	repaired["required"] = jsonStringArray(required)
	delete(repaired, "anyOf")
	return repaired
}

func appendDescription(existing any, suffix string) string {
	description, _ := existing.(string)
	if strings.Contains(description, suffix) {
		return description
	}
	if strings.TrimSpace(description) == "" {
		return suffix
	}
	return strings.TrimSpace(description) + " " + suffix
}

func jsonStringArray(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}

func nonEmptyStringSchema(source map[string]any) map[string]any {
	copy := cloneSchemaObject(source)
	copy["type"] = "string"
	copy["minLength"] = 1
	return copy
}

func cloneSchemaObject(source map[string]any) map[string]any {
	copy := make(map[string]any, len(source)+1)
	for key, value := range source {
		copy[key] = value
	}
	return copy
}

func stringList(value any) []string {
	switch values := value.(type) {
	case []string:
		return append([]string(nil), values...)
	case []any:
		out := make([]string, 0, len(values))
		for _, value := range values {
			if item, ok := value.(string); ok {
				out = append(out, item)
			}
		}
		return out
	default:
		return nil
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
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
