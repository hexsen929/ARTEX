package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestRecordFactResolvesOnlyWithRecordedEvidence(t *testing.T) {
	store := guardTaskStore(t)
	intentID, err := store.AddIntent(map[string]any{"summary": "review the service response"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	hintID, err := store.AddNode(db.KindHint, map[string]any{"text": "confirm the observed response"}, 1, "active", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewToolSet(store, "worker").recordFact()

	if _, err := store.AppendActivity(db.Activity{
		NodeID:  &intentID,
		Worker:  "worker",
		Kind:    "tool_result",
		Tool:    "fixture_http",
		Summary: "Observed HTTP response status 200",
		Detail:  "Observed HTTP response status 200 with the expected content type",
	}); err != nil {
		t.Fatal(err)
	}
	confirmed := callGuardTool(t, tool, fmt.Sprintf(`{"facts":[{"summary":"Observed response confirmed","intent_id":%d,"confidence":"observed","source":"tool_output","evidence":"Observed HTTP response status 200","resolved_hint_id":%d}]}`, intentID, hintID))
	if confirmed.IsError {
		t.Fatalf("record confirmed fact: %s", confirmed.Flatten())
	}
	var result struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.Unmarshal([]byte(confirmed.Flatten()), &result); err != nil || len(result.IDs) != 1 || result.IDs[0] <= 0 {
		t.Fatalf("record_fact result %q, err=%v", confirmed.Flatten(), err)
	}
	resolved, err := store.GetNode(hintID)
	if err != nil || resolved == nil || resolved.State != "resolved" {
		t.Fatalf("hint after verified fact = %+v, err=%v", resolved, err)
	}

	secondHint, err := store.AddNode(db.KindHint, map[string]any{"text": "needs direct evidence"}, 1, "active", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	unverified := callGuardTool(t, tool, fmt.Sprintf(`{"facts":[{"summary":"Unverified response claim","intent_id":%d,"confidence":"observed","source":"target_response","evidence":"no matching activity exists here","resolved_hint_id":%d}]}`, intentID, secondHint))
	if unverified.IsError {
		t.Fatalf("unverified fact should be recorded without resolving its hint: %s", unverified.Flatten())
	}
	remaining, err := store.GetNode(secondHint)
	if err != nil || remaining == nil || remaining.State != "active" {
		t.Fatalf("hint after unverified fact = %+v, err=%v", remaining, err)
	}
}

func TestParameterProbeFactRequiresBothControls(t *testing.T) {
	store := guardTaskStore(t)
	intentID, err := store.AddIntent(map[string]any{"summary": "test a query parameter with real and missing values", "test_kind": "parameter_probe"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	tool := NewToolSet(store, "worker").recordFact()
	before, err := store.ListByKind(db.KindFact, 100)
	if err != nil {
		t.Fatal(err)
	}
	missing := callGuardTool(t, tool, fmt.Sprintf(`{"facts":[{"summary":"parameter result","intent_id":%d,"confidence":"inferred"}]}`, intentID))
	if !missing.IsError || !strings.Contains(missing.Flatten(), "parameter_probe is required") {
		t.Fatalf("parameter fact without controls was not refused: %s", missing.Flatten())
	}
	after, err := store.ListByKind(db.KindFact, 100)
	if err != nil || len(after) != len(before) {
		t.Fatalf("refused parameter fact wrote nodes: %d before, %d after, err=%v", len(before), len(after), err)
	}
	probeJSON, err := json.Marshal(validParameterProbe())
	if err != nil {
		t.Fatal(err)
	}
	valid := callGuardTool(t, tool, fmt.Sprintf(`{"facts":[{"summary":"parameter result","intent_id":%d,"confidence":"inferred","parameter_probe":%s}]}`, intentID, probeJSON))
	if valid.IsError {
		t.Fatalf("valid parameter fact rejected: %s", valid.Flatten())
	}
}

func TestRecordFactRouteObservationWithQueryParameterDoesNotRequireProbe(t *testing.T) {
	store := guardTaskStore(t)
	intentID, err := store.AddIntent(map[string]any{
		"summary": "Review app routes and report endpoint shapes, including URLs with query parameters",
	}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	tool := NewToolSet(store, "worker").recordFact()
	result := callGuardTool(t, tool, fmt.Sprintf(`{"facts":[{"summary":"Observed a usage query-string route","detail":"Frontend references /api/profile?only=usage while reviewing routes","intent_id":%d,"confidence":"inferred"}]}`, intentID))
	if result.IsError || !strings.Contains(result.Flatten(), "\"ids\":[") {
		t.Fatalf("ordinary route observation was rejected as a parameter probe: %s", result.Flatten())
	}
}

func TestRecordFactIgnoresNegatedParameterTestInParentIntent(t *testing.T) {
	store := guardTaskStore(t)
	intentID, err := store.AddIntent(map[string]any{
		"summary": "Review the new billing routes; do not repeat parameter pollution testing",
	}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	tool := NewToolSet(store, "worker").recordFact()
	result := callGuardTool(t, tool, fmt.Sprintf(`{"facts":[{"summary":"Billing routes and page assets were inventoried","detail":"The page lists wallet, subscription and audit-log features","intent_id":%d,"confidence":"inferred"}]}`, intentID))
	if result.IsError {
		t.Fatalf("negated parent intent text must not force parameter_probe evidence: %s", result.Flatten())
	}
}

func TestRecordFactAcceptsJSONEncodedFactsArrayFromProvider(t *testing.T) {
	store := guardTaskStore(t)
	intentID, err := store.AddIntent(map[string]any{"summary": "inventory page assets"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	tools := NewToolSet(store, "worker")
	tool := tools.recordFact()
	items, err := json.Marshal([]map[string]any{{
		"summary": "Page assets were inventoried", "detail": "The response exposes a new set of page assets",
		"intent_id": intentID, "confidence": "inferred",
	}})
	if err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(map[string]any{"facts": string(items)})
	if err != nil {
		t.Fatal(err)
	}
	result := callGuardTool(t, tool, string(input))
	if result.IsError || !strings.Contains(result.Flatten(), `"ids":[`) {
		t.Fatalf("valid JSON-encoded facts array was not normalized and recorded: %s", result.Flatten())
	}
	if got := tools.Writes().Facts; got != 1 {
		t.Fatalf("recorded facts=%d, want 1", got)
	}
}
