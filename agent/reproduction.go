package agent

import (
	"encoding/json"
	"github.com/hexsen929/openai/db"
)

func ReproductionSchema() map[string]any {
	shortestStep := obj(map[string]any{
		"title":    str("One necessary step in the shortest reproducible chain"),
		"request":  str("Request or command for this step"),
		"expected": str("Expected observation"),
		"proves":   str("What this step proves"),
	}, "title", "request", "expected")
	return map[string]any{"type": "object", "description": "Saved observations, never a new probe or verification claim. Before saving or publishing an important finding report, include the shortest reproducible chain of at most five necessary steps, and explain why the observed chain is longer when it exceeds twice that length. Reference only traffic already bound to this finding.", "properties": map[string]any{
		"entry_point": str("Observed entry point"), "provenance": str("Source of these saved observations"),
		"prerequisites":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 16},
		"shortest_path":           map[string]any{"type": "array", "description": "The shortest chain that reproduces the reported impact, at most five necessary steps. Each step states its request and expected observation.", "items": shortestStep, "minItems": 1, "maxItems": 5},
		"actual_chain_difference": str("When the observed chain uses more than twice as many steps as shortest_path, explain why the extra steps were necessary"),
		"steps": map[string]any{"type": "array", "minItems": 1, "maxItems": 32, "items": obj(map[string]any{
			"title": str("Observed action"), "request": str("Actual request or command"), "response": str("Actual response or output; mark truncation"), "expected": str("Expected observation"), "proves": str("Proof and limitations"), "traffic_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 8},
		}, "title")},
	}, "required": []string{"steps"}}
}

// Keep optional presentation data from discarding a native finding. Explicit
// edits still reject invalid steps; an agent report omits malformed optional
// data with a visible note and preserves the base registration contract.
func normalizeReportedReproduction(raw json.RawMessage, refs []db.TrafficRef) (*db.Reproduction, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, ""
	}
	var r *db.Reproduction
	if json.Unmarshal(raw, &r) != nil || r == nil || r.Validate() != nil {
		return nil, "Optional structured reproduction was omitted because it was invalid; the native finding was preserved."
	}
	allowed := map[string]bool{}
	for _, ref := range refs {
		allowed[ref.TrafficID] = true
	}
	omitted := false
	for i := range r.Steps {
		kept := []string{}
		for _, id := range r.Steps[i].TrafficIDs {
			if allowed[id] {
				kept = append(kept, id)
			} else {
				omitted = true
			}
		}
		r.Steps[i].TrafficIDs = kept
	}
	if omitted {
		return r, "Unbound traffic IDs were omitted from the saved reproduction; the native finding and observed steps were preserved."
	}
	return r, ""
}
