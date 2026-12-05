package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hexsen929/openai/agent"
)

func TestIntentChainCatalogUpgradePreservesSingleAndBatchOperatorFields(t *testing.T) {
	skipWithoutDSN(t)
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	for _, seed := range agent.BuiltinToolSeeds() {
		if seed.Key == "add_intent" {
			raw, _ := json.Marshal(seed.Schema)
			bindings, _ := json.Marshal(seed.Agents)
			if err := m.pg.SeedTool(seed.Key, seed.Desc, raw, bindings); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	old, err := m.pg.GetTool("add_intent")
	if err != nil || old == nil {
		t.Fatal("missing add_intent", err)
	}
	bindings, _ := json.Marshal(old.Agents)
	t.Cleanup(func() { _ = m.pg.UpdateTool(old.Key, old.Description, old.Schema, bindings, old.Enabled) })
	legacy := json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string","description":"operator single"},"intents":{"type":"array","items":{"type":"object","properties":{"summary":{"type":"string","description":"operator batch"}},"required":["summary"]}}}}`)
	if err := m.pg.UpdateTool("add_intent", "operator tool", legacy, json.RawMessage(`["planner"]`), false); err != nil {
		t.Fatal(err)
	}
	s := &Server{m: m}
	for range 2 {
		s.seedIntentChainSchema()
	}
	got, err := m.pg.GetTool("add_intent")
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Description != "operator tool" || !reflect.DeepEqual(got.Agents, []string{"planner"}) {
		t.Fatal("catalog upgrade reset operator metadata", got)
	}
	var schema map[string]any
	if err := json.Unmarshal(got.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	props := schema["properties"].(map[string]any)
	batch := props["intents"].(map[string]any)["items"].(map[string]any)
	batchProps := batch["properties"].(map[string]any)
	if props["chain_tags"] == nil || batchProps["chain_tags"] == nil {
		t.Fatal("upgraded catalog omits chain tags from a supported input shape", schema)
	}
	if props["summary"].(map[string]any)["description"] != "operator single" || batchProps["summary"].(map[string]any)["description"] != "operator batch" || !reflect.DeepEqual(batch["required"], []any{"summary"}) {
		t.Fatal("catalog upgrade replaced existing input contracts", schema)
	}
}
