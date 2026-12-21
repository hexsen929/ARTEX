package intercept

import "testing"

func TestAssessActionDistinguishesReadOnlyBulkAndStateChangingTraffic(t *testing.T) {
	tests := []struct {
		name, tool, input, url, method string
		network                        bool
		level                          int
		methodOut                      string
	}{
		{name: "read fetch", tool: "WebFetch", url: "https://fixture.invalid/path", method: "GET", network: true, level: 1, methodOut: "GET"},
		{name: "custom POST", tool: "http", url: "https://fixture.invalid/write", method: "POST", network: true, level: 2, methodOut: "POST"},
		{name: "bulk enum", tool: "Bash", input: `{"command":"nuclei -u https://fixture.invalid"}`, network: true, level: 2, methodOut: "GET"},
		{name: "high-intensity probe", tool: "Bash", input: `{"command":"sqlmap -u https://fixture.invalid/id=1"}`, network: true, level: 3, methodOut: "GET"},
		{name: "metadata only", tool: "record_fact", input: `{"summary":"HTTP 403 from fixture.invalid"}`, network: false, level: 1, methodOut: "GET"},
		{name: "custom PUT", tool: "custom_http", url: "https://fixture.invalid/update", method: "PUT", network: true, level: 2, methodOut: "PUT"},
		{name: "WebFetch is network", tool: "WebFetch", input: `{"url":"https://fixture.invalid"}`, url: "https://fixture.invalid", method: "GET", network: true, level: 1, methodOut: "GET"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AssessAction(tt.tool, []byte(tt.input), tt.url, tt.method)
			if got.Network != tt.network || got.RequiredLevel != tt.level || got.Method != tt.methodOut {
				t.Fatalf("assessment=%+v", got)
			}
		})
	}
}
