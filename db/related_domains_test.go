package db

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestRelatedDomainSuggestionsRequireIndependentCorrelationsAndAutoAddAtThreshold(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTask(fmt.Sprintf("related-domain-%d", time.Now().UnixNano()), "discover associated test hosts", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()
	store := d.Exploration(task.ExplorationID)
	assets := d.Assets()
	if _, err := assets.AddAgentScope(task.ID, "root_domain", "in-scope.example.test", "declared scope", "manual"); err != nil {
		t.Fatal(err)
	}
	first, err := store.AddNode(KindFact, map[string]any{"summary": "Certificate SAN includes api.related.example", "source": "target_response", "confidence": "observed", "provenance": "recorded_activity"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AddNode(KindFact, map[string]any{"summary": "The related host shares the production backend", "source": "tool_output", "confidence": "observed", "provenance": "recorded_activity"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	row, err := assets.RecordRelatedDomainSignal(t.Context(), task.ID, first, "api.related.example", "certificate_san")
	if err != nil || row == nil || row.Status != "pending" || row.Confidence != 35 {
		t.Fatalf("first correlation row=%+v err=%v", row, err)
	}
	row, err = assets.RecordRelatedDomainSignal(t.Context(), task.ID, second, "api.related.example", "same_backend")
	if err != nil || row == nil || row.Status != "auto_added" || row.Confidence != 70 || len(row.SourceFactIDs) != 2 {
		t.Fatalf("second correlation row=%+v err=%v", row, err)
	}
	scope, err := assets.ListTaskScope(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range scope {
		if entry.Domain == "api.related.example" && entry.Source == "agent" && entry.Expanded {
			found = true
		}
	}
	if !found {
		t.Fatalf("high-confidence associated domain was not added to task scope: %+v", scope)
	}
	if _, err := assets.RecordRelatedDomainSignal(t.Context(), task.ID, first, "api.related.example", "unknown_signal"); err == nil {
		t.Fatal("unknown correlation signal accepted")
	}
	if _, err := assets.RecordRelatedDomainSignal(t.Context(), task.ID, first, "in-scope.example.test", "external_link"); err != nil {
		t.Fatal(err)
	}
	// An already declared target must not create a related-domain suggestion.
	rows, err := d.ListRelatedDomainSuggestions(t.Context(), task.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range rows {
		if candidate.Domain == "in-scope.example.test" {
			t.Fatalf("already scoped host was suggested: %+v", candidate)
		}
	}
	if _, err := json.Marshal(row); err != nil {
		t.Fatal(err)
	}
}
