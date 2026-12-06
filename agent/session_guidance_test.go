package agent

import (
	"strings"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestManagedSessionGuidanceFollowsAvailableTools(t *testing.T) {
	if got := managedSessionGuidance([]actool.CoreTool{ragTool("record_fact", "record")}); got != "" {
		t.Fatalf("agent without session tools received session instructions: %q", got)
	}
	got := managedSessionGuidance([]actool.CoreTool{
		ragTool("register_session", "register"), ragTool("list_sessions", "list"),
		ragTool("tunnel_probe", "probe"), ragTool("tunnel_deploy", "deploy"),
	})
	for _, want := range []string{"register_session", "list_sessions", "tunnel_probe", "tunnel_deploy", "scope and approvals"} {
		if !strings.Contains(got, want) {
			t.Errorf("guidance missing %q: %s", want, got)
		}
	}
	for _, hidden := range []string{"tunnel_teardown", "session_eval", "session_exec"} {
		if strings.Contains(got, hidden) {
			t.Errorf("guidance advertised unavailable tool %q: %s", hidden, got)
		}
	}
}
