package agent

import (
	"encoding/json"
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestRecordCoveragePublishesDiscoveryTypes(t *testing.T) {
	schema := NewToolSet(nil, "worker").recordCoverage().InputSchema()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var published map[string]any
	if err := json.Unmarshal(raw, &published); err != nil {
		t.Fatal(err)
	}
	input := `{"surface":"https://fixture.example/api/","risk_area":"route_discovery","outcome":"no_issue_found","discovery_artifact":{"wordlist_run":{"wordlist":"fixture routes","entries_tested":65,"discovered":[]},"nested_paths":["/api/models"],"parameter_probes":[{"baseline":{"value":"valid-user","real":true,"status":200,"bytes":14,"param_hits":["Authorization"],"snippet":"authenticated"},"control":{"value":"definitely-nonexistent","status":401,"bytes":8,"param_hits":[]},"same_ua":true,"interval_ms":250,"diff":"valid identity receives a different response"}],"parameters_tested":["Authorization"],"method_matrix":["GET: 401","POST: 401"],"static_docs_js_reviewed":["fixture.js"]}}`
	if err := actool.ValidateInput(published, json.RawMessage(input)); err != nil {
		t.Fatalf("published schema rejects the handler's supported shape: %v", err)
	}
	var decoded struct {
		Artifact DiscoveryArtifact `json:"discovery_artifact"`
	}
	if err := json.Unmarshal([]byte(input), &decoded); err != nil || len(decoded.Artifact.MissingChecks()) != 0 {
		t.Fatal("published valid shape disagrees with the handler", err)
	}
	for _, tc := range []struct{ input, field string }{
		{strings.Replace(input, `"discovered":[]`, `"discovered":0`, 1), "discovered"},
		{strings.Replace(input, `"method_matrix":["GET: 401","POST: 401"]`, `"method_matrix":{"GET":"401"}`, 1), "method_matrix"},
		{strings.Replace(input, `"nested_paths":["/api/models"]`, `"nested_paths":[65]`, 1), "nested_paths"},
	} {
		if err := actool.ValidateInput(published, json.RawMessage(tc.input)); err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Fatalf("expected a named type error for %s, got %v", tc.field, err)
		}
	}
}
