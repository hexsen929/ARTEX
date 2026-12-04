package server

import (
	"encoding/json"
	"slices"
	"testing"
)

// Exercise the real host constructors and domain catalog, rather than treating
// stale database tool rows as evidence that these templates can run.
func TestEveryExpertTemplateHasCallableRequiredTools(t *testing.T) {
	g := newGateServer(t)
	runtime := g.s.expertRuntimeTools()
	var definitions []expertTemplate
	if err := json.Unmarshal(expertDefinitions, &definitions); err != nil {
		t.Fatal(err)
	}
	for _, definition := range definitions {
		for _, name := range definition.Tools {
			if !slices.Contains(definition.OptionalTools, name) && !runtime[name] {
				t.Errorf("%s requires an unimplemented tool: %s", definition.Key, name)
			}
			if slices.Contains([]string{"confirm_fact", "reverse_listen", "vps_exec"}, name) {
				t.Errorf("%s still declares obsolete or separately bound capability %s", definition.Key, name)
			}
		}
	}
}

func TestExpertCapabilitySchemaUpgradePreservesOperatorSettings(t *testing.T) {
	g := newGateServer(t)
	original, err := g.m.pg.GetTool("add_credential")
	if err != nil || original == nil {
		t.Fatal(original, err)
	}
	t.Cleanup(func() {
		bindings, _ := json.Marshal(original.Agents)
		_, err := g.m.pg.Exec(`UPDATE tools SET schema=$1,description=$2,enabled=$3,deferred=$4,agents=$5 WHERE key='add_credential'`, original.Schema, original.Description, original.Enabled, original.Deferred, bindings)
		if err != nil {
			t.Error(err)
		}
	})
	old := `{"type":"object","required":["cred_type","secret","source"],"properties":{"cred_type":{"type":"string"},"secret":{"type":"string","description":"Operator secret annotation"},"source":{"type":"string"}}}`
	if _, err := g.m.pg.Exec(`UPDATE tools SET schema=$1,description='Operator description',enabled=false,deferred=true,agents='["fixture_role"]'::jsonb WHERE key='add_credential'`, old); err != nil {
		t.Fatal(err)
	}
	g.s.seedExpertCapabilityTools()
	row, err := g.m.pg.GetTool("add_credential")
	if err != nil || row == nil {
		t.Fatal(row, err)
	}
	if row.Description != "Operator description" || row.Enabled || !row.Deferred || !slices.Equal(row.Agents, []string{"fixture_role"}) {
		t.Fatal("input-contract repair changed operator settings", row)
	}
	var schema struct {
		Required             []string                  `json:"required"`
		Properties           map[string]map[string]any `json:"properties"`
		AdditionalProperties bool                      `json:"additionalProperties"`
	}
	if err := json.Unmarshal(row.Schema, &schema); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(schema.Required, "kind") || slices.Contains(schema.Required, "cred_type") || slices.Contains(schema.Required, "source") || schema.Properties["kind"] == nil || schema.Properties["source"] != nil || schema.AdditionalProperties {
		t.Fatalf("old imported schema still overrides the callable adapter: %s", row.Schema)
	}
	if schema.Properties["secret"]["description"] != "Operator secret annotation" {
		t.Fatal("compatible operator annotation was lost")
	}
	before := string(row.Schema)
	g.s.seedExpertCapabilityTools()
	row, err = g.m.pg.GetTool("add_credential")
	if err != nil || string(row.Schema) != before {
		t.Fatal("second schema upgrade was not idempotent", err)
	}
}
