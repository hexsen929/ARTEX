package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hexsen929/openai/agent/chainskel"
)

func TestIntentChainSchemaCoversSingleAndBatch(t *testing.T) {
	schema := NewToolSet(nil, "planner").addIntent().InputSchema()
	props := schema["properties"].(map[string]any)
	item := props["intents"].(map[string]any)["items"].(map[string]any)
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
