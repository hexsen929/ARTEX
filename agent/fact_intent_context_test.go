package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestRecordFactGoalIDReportsCurrentIntentWithoutWriting(t *testing.T) {
	store := guardTaskStore(t)
	goal := addGuardNode(t, store, db.KindGoal, map[string]any{"description": "fixture goal"}, "open")
	intent := addGuardNode(t, store, db.KindIntent, map[string]any{"summary": "serves the fixture goal"}, "running")
	tools := NewToolSet(store, "worker")
	tools.SetOwnerNode(intent)
	result := callGuardTool(t, tools.recordFact(), fmt.Sprintf(`{"facts":[{"summary":"fixture observation","intent_id":%d}]}`, goal))
	var receipt struct {
		IDs     []int64           `json:"ids"`
		Errors  map[string]string `json:"errors"`
		Current int64             `json:"current_intent_id"`
	}
	if err := json.Unmarshal([]byte(result.Flatten()), &receipt); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("intent_id=%d is a goal node", goal), fmt.Sprintf("current_intent_id=%d", intent), "omit intent_id"} {
		if !strings.Contains(receipt.Errors["0"], want) {
			t.Errorf("error did not explain %q: %s", want, result.Flatten())
		}
	}
	if !result.IsError || receipt.Current != intent || len(receipt.IDs) != 1 || receipt.IDs[0] != 0 || tools.Writes().Facts != 0 {
		t.Fatal("invalid explicit goal was silently rewritten or stored", result.Flatten())
	}
	valid := callGuardTool(t, tools.recordFact(), `{"facts":[{"summary":"fixture observation"}]}`)
	if valid.IsError {
		t.Fatal(valid.Flatten())
	}
	ids, err := store.FactsYielded(intent)
	if err != nil || len(ids) != 1 || tools.Writes().Facts != 1 {
		t.Fatal("omitting intent_id did not link the current intent", ids, err)
	}
}

func TestRecordFactForeignIntentStillRejectedWithLocalContext(t *testing.T) {
	store, other := guardTaskStore(t), guardTaskStore(t)
	intent := addGuardNode(t, store, db.KindIntent, map[string]any{"summary": "current"}, "running")
	foreign := addGuardNode(t, other, db.KindIntent, map[string]any{"summary": "private unrelated summary"}, "open")
	tools := NewToolSet(store, "worker")
	tools.SetOwnerNode(intent)
	result := callGuardTool(t, tools.recordFact(), fmt.Sprintf(`{"facts":[{"summary":"fixture","intent_id":%d}]}`, foreign))
	if !result.IsError || !strings.Contains(result.Flatten(), "was not found in this task") || !strings.Contains(result.Flatten(), fmt.Sprintf("current_intent_id=%d", intent)) || strings.Contains(result.Flatten(), "private unrelated summary") || tools.Writes().Facts != 0 {
		t.Fatal("foreign write boundary or useful local error was lost", result.Flatten())
	}
}

func TestRecordFactMalformedArrayRetainsStrictContractAndCurrentIntent(t *testing.T) {
	store := guardTaskStore(t)
	intent := addGuardNode(t, store, db.KindIntent, map[string]any{"summary": "current"}, "running")
	tools := NewToolSet(store, "worker")
	tools.SetOwnerNode(intent)
	result := callGuardTool(t, tools.recordFact(), `{"facts":"[not json]"}`)
	if !result.IsError || !strings.Contains(result.Flatten(), "facts string must contain a valid JSON array") || !strings.Contains(result.Flatten(), fmt.Sprintf("current_intent_id=%d", intent)) || tools.Writes().Facts != 0 {
		t.Fatal("malformed stringified array was accepted or current context was omitted", result.Flatten())
	}
}
