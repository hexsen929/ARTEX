package intercept

import (
	"encoding/json"
	"testing"
)

func TestCredentialInventoryToolsDoNotTreatRecordedValuesAsNetworkTargets(t *testing.T) {
	input := []byte(`{"domain":"fixture.example","secret":"https://private.example:8443/token","username":"192.0.2.44","note":"observed at https://source.example:443/path","host":"203.0.113.8:8080"}`)
	for _, name := range []string{"add_credential", "list_credentials", "credential_reuse_plan"} {
		if got := ExtractTargets(name, input); len(got) != 0 {
			t.Fatal("local credential inventory operation was interpreted as network I/O", name, got)
		}
		wrapped, err := json.Marshal(map[string]any{"tool_name": name, "params": json.RawMessage(input)})
		if err != nil {
			t.Fatal(err)
		}
		if got := ExtractTargets(executeExtraTool, wrapped); len(got) != 0 {
			t.Fatal("deferred local inventory operation was interpreted as network I/O", name, got)
		}
	}
	if got := ExtractTargets("new_unknown_network_tool", input); len(got) == 0 {
		t.Fatal("local inventory exception disabled default network target extraction")
	}
}
