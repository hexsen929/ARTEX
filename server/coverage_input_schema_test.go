package server

import (
	"encoding/json"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestCoverageInputSchemaRepairsStoredContract(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	pg := s.m.pg
	before, err := pg.GetTool("record_coverage")
	if err != nil || before == nil {
		t.Fatal("record_coverage seed missing", err)
	}
	bindings, _ := json.Marshal(before.Agents)
	t.Cleanup(func() { pg.UpdateTool(before.Key, before.Description, before.Schema, bindings, before.Enabled) })
	oldSchema := json.RawMessage(`{"type":"object","required":["surface","risk_area","outcome"],"properties":{"surface":{"type":"string","description":"operator annotation"},"risk_area":{"type":"string"},"outcome":{"type":"string"},"discovery_artifact":{"type":"object"}}}`)
	if err := pg.UpdateTool(before.Key, "operator description", oldSchema, json.RawMessage(`["worker"]`), false); err != nil {
		t.Fatal(err)
	}
	s.seedCoverageInputSchema()
	after, err := pg.GetTool(before.Key)
	if err != nil || after == nil || after.Enabled || after.Description != "operator description" || len(after.Agents) != 1 || after.Agents[0] != "worker" {
		t.Fatal("schema repair changed operator configuration", err)
	}
	var schema map[string]any
	_ = json.Unmarshal(after.Schema, &schema)
	properties := schema["properties"].(map[string]any)
	if properties["surface"].(map[string]any)["description"] != "operator annotation" {
		t.Fatal("unrelated schema annotation changed")
	}
	badInput := json.RawMessage(`{"surface":"fixture","risk_area":"route_discovery","outcome":"no_issue_found","discovery_artifact":{"wordlist_run":{"wordlist":"fixture","entries_tested":65,"discovered":0},"nested_paths":[],"parameters_tested":[],"method_matrix":[],"static_docs_js_reviewed":[]}}`)
	if err := actool.ValidateInput(schema, badInput); err == nil {
		t.Fatal("stored schema still accepts a numeric discovered field")
	}
	s.seedCoverageInputSchema()
	again, _ := pg.GetTool(before.Key)
	if string(again.Schema) != string(after.Schema) {
		t.Fatal("schema repair is not idempotent")
	}
}
