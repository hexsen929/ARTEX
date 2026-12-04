package intercept

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTraceSanitizedSnapshotPreservesExactOriginalInputCorrelation(t *testing.T) {
	ctx, trace := WithTrace(t.Context(), "synthetic local inventory write", nil)
	original := []byte(`{"secret":"synthetic-trace-credential-secret","username":"synthetic-trace-credential-user"}`)
	snapshot := []byte(`{"secret":"[redacted]","username":"[redacted]"}`)
	trace.StartSnapshot("inventory-call", "add_credential", original, snapshot)
	audit := auditFor(WithCall(ctx, "add_credential", original), Decision{Action: "ask"}, original, "pending")
	if audit.Correlation != "exact" || audit.ToolUseID != "inventory-call" || audit.InputDigest != digestInput(original) || audit.InputDigest == digestInput(snapshot) {
		t.Fatal("redaction changed input correlation", audit.Correlation, audit.ToolUseID)
	}
	// The current call enters the *next* call's context snapshot. Its original
	// arguments must not appear there, while the same paired tool ID survives.
	trace.Start("next-call", "list_credentials", []byte(`{}`))
	next := auditFor(WithCall(ctx, "list_credentials", []byte(`{}`)), Decision{Action: "ask"}, nil, "pending")
	encoded, err := json.Marshal(next)
	if err != nil || strings.Contains(string(encoded), "synthetic-trace-credential-secret") || strings.Contains(string(encoded), "synthetic-trace-credential-user") || len(next.Context) != 1 || next.Context[0].ToolUseID != "inventory-call" || next.Context[0].Text != string(snapshot) {
		t.Fatal("raw arguments leaked into trace context or its tool identity was lost", err)
	}
	var completed bool
	trace.bind("inventory-call", func(status, _ string, _ bool) { completed = status == "succeeded" })
	trace.Complete("inventory-call", `{"id":1}`, false)
	if !completed {
		t.Fatal("redacted call did not bind to its actual execution result")
	}
}
