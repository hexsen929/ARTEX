package agent

import (
	"encoding/json"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent/chainskel"
)

func TestIntentChainSchemaCoversSingleAndBatch(t *testing.T) {
	schema := NewToolSet(nil, "planner").addIntent().InputSchema()
	props := schema["properties"].(map[string]any)
	item := props["intents"].(map[string]any)["items"].(map[string]any)
	if !containsString(stringList(schema["required"]), "summary") {
		t.Fatalf("summary must be required on every call: %#v", schema["required"])
	}
	if _, ok := schema["anyOf"]; ok {
		t.Fatal("provider-incompatible anyOf contract remains")
	}
	if props["summary"].(map[string]any)["minLength"] != 1 ||
		props["intents"].(map[string]any)["minItems"] != 1 {
		t.Fatal("single summary and batch must reject empty values")
	}
	if !containsString(stringList(item["required"]), "summary") {
		t.Fatal("each batch item must require a summary")
	}
	for _, input := range []string{
		"{}",
		"{\"intents\":[{\"summary\":\"batch item\"}]}",
		"{\"summary\":\"batch\",\"intents\":[{}]}",
	} {
		if err := actool.ValidateInput(schema, json.RawMessage(input)); err == nil {
			t.Fatalf("invalid intent call passed schema validation: %s", input)
		}
	}
	for _, input := range []string{
		"{\"summary\":\"single direction\"}",
		"{\"summary\":\"batch label\",\"intents\":[{\"summary\":\"first\"},{\"summary\":\"second\"}]}",
	} {
		if err := actool.ValidateInput(schema, json.RawMessage(input)); err != nil {
			t.Fatalf("valid intent call failed schema validation: %s: %v", input, err)
		}
	}
	for _, fields := range []map[string]any{props, item["properties"].(map[string]any)} {
		if fields["chain_tags"] == nil {
			t.Fatal("chain tags missing from a supported intent input shape")
		}
	}
	if _, err := json.Marshal(schema); err != nil {
		t.Fatal("intent schema contains a cycle", err)
	}
	_, err := NewToolSet(nil, "planner").addOneIntent(intentItem{Summary: "fixture", ChainTags: []string{"not-a-category"}})
	if err == nil || !strings.Contains(err.Error(), "chain_tags") {
		t.Fatal("invalid tag was not rejected before storage", err)
	}
}

func TestDecorateToolRepairsStoredAddIntentSchemaWithoutDroppingCustomFields(t *testing.T) {
	base := NewToolSet(nil, "planner").addIntent()
	stored := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": map[string]any{"type": "string", "description": "operator-edited summary"},
			"intents": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"summary":    map[string]any{"type": "string", "description": "operator-edited item summary"},
						"acceptance": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	decorated := DecorateTool(base, "operator description", stored)
	got := decorated.InputSchema()
	if got["description"] != nil {
		t.Fatalf("repair unexpectedly changed unrelated schema: %#v", got)
	}
	if !strings.HasPrefix(decorated.Description(), "operator description") ||
		!strings.Contains(decorated.Description(), "every call requires a non-empty top-level summary") {
		t.Fatal("repair must preserve the stored description and add the required input contract")
	}
	props := got["properties"].(map[string]any)
	if props["intents"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)["acceptance"] == nil {
		t.Fatal("repair dropped a stored custom property")
	}
	if !strings.HasPrefix(props["summary"].(map[string]any)["description"].(string), "operator-edited summary") {
		t.Fatal("repair changed the stored summary description")
	}
	if !containsString(stringList(got["required"]), "summary") {
		t.Fatal("stored schema override does not require the batch label")
	}
	if got["anyOf"] != nil {
		t.Fatal("stored schema retained a provider-incompatible anyOf")
	}
	item := props["intents"].(map[string]any)["items"].(map[string]any)
	if !containsString(stringList(item["required"]), "summary") {
		t.Fatal("stored batch schema does not require each item's summary")
	}
}

func TestIntentStuckHooksPreserveGuardAndPersistOneNotification(t *testing.T) {
	inner := &countHooks{}
	detector := NewStuckDetector(testStuckConfig())
	ctx := WithIntentStuckDetector(t.Context(), detector)
	notifications := 0
	hooks := intentStuckHooks(ctx, inner, json.RawMessage(`{"chain_tags":["web"]}`), func(event StuckEvent, message string) {
		notifications++
		if event.N != 1 || !strings.Contains(message, "[web]") {
			t.Fatal(event, message)
		}
	})
	for range 3 {
		hooks.PostToolUse(ctx, "Bash", nil, []byte("same failure"), true)
	}
	if notifications != 1 || inner.post != 3 {
		t.Fatal(notifications, inner.post)
	}
	if block, message, _ := hooks.PreToolUse(ctx, "Bash", nil); !block || message == "" {
		t.Fatal("stuck hint was not injected before execution")
	}
	// countHooks deliberately blocks: after the reminder is consumed the
	// wrapper must preserve that decision, not allow the tool through.
	if block, message, _ := hooks.PreToolUse(ctx, "Bash", nil); !block || message != "blocked" || inner.pre != 1 {
		t.Fatal("normal target guard decision was not preserved after the reminder")
	}
	// Rewrapping for a transport retry keeps the same finite detector.
	if got := intentStuckHooks(ctx, inner, nil, nil).(*chainHooks).detector; got != detector {
		t.Fatal("retry reset the intent detector")
	}
}

func TestIntentProgressResetsStuckHistoryWithoutResettingQuota(t *testing.T) {
	detector := NewStuckDetector(testStuckConfig())
	hooks := intentStuckHooks(WithIntentStuckDetector(t.Context(), detector), nil, nil, nil)
	for range 3 {
		hooks.PostToolUse(t.Context(), "Bash", nil, []byte("same"), false)
	}
	_, _ = detector.Drain()
	hooks.PostToolUse(t.Context(), "record_fact", nil, []byte("saved"), false)
	if detector.Fires() != 1 || detector.consecSig != 0 {
		t.Fatal("new persisted knowledge did not reset the run while preserving quota")
	}
}

func TestChainRulesArePresentInWorkerAndPlannerSystems(t *testing.T) {
	if !strings.Contains(workerSystem("", "", "fixture", "fixture"), chainskel.WorkerMetaRules) {
		t.Fatal("worker rules not wired")
	}
	if !strings.Contains(plannerSystem("fixture", "fixture", "fixture"), chainskel.PlannerMetaRules) {
		t.Fatal("planner rules not wired")
	}
}

func TestStuckNormalizationPreservesObservableDifferences(t *testing.T) {
	for _, pair := range [][2]string{{"status=200", "status=403"}, {"Content-Length: 291", "Content-Length: 415"}, {"elapsed=3s", "elapsed=7s"}, {`{"value":12}`, `{"value":13}`}} {
		if normalizeStuckOutput(pair[0]) == normalizeStuckOutput(pair[1]) {
			t.Fatal("real observation was erased", pair)
		}
	}
}

func TestStuckSignatureDoesNotIgnoreProgressPastCommonPrefix(t *testing.T) {
	detector := NewStuckDetector(testStuckConfig())
	prefix := strings.Repeat("common header ", 50)
	for _, suffix := range []string{"new value 12", "new value 13", "new value 14"} {
		if event := detector.Observe("Bash", prefix+suffix, false); event != nil {
			t.Fatal("new output after common prefix was labelled identical", event)
		}
	}
}
