package agent

import (
	"strings"

	actool "github.com/Autumn-27/norma/tool"
)

// managedSessionGuidance preserves the private edition's session bookkeeping
// advice after tool resolution. It advertises only tools the current agent can
// actually call, including when a custom prompt replaces the default body.
func managedSessionGuidance(tools []actool.CoreTool) string {
	available := map[string]bool{}
	for _, tool := range tools {
		available[tool.Name()] = true
	}
	var lines []string
	if available["register_session"] {
		lines = append(lines, "When the authorized work yields a session, use register_session to record the existing connection in the managed inventory. Do not leave an untracked connection or store passwords in prose facts.")
	}
	if available["list_sessions"] {
		lines = append(lines, "Before reusing an existing session, call list_sessions for the current task and use its session identifier. Reuse the managed connection; do not reconstruct its protocol with Bash.")
	}
	if available["session_eval"] && available["session_exec"] {
		lines = append(lines, "If session_exec reports that shell execution is disabled, use session_eval only for the permitted task operations supported by that session; do not retry shell commands to bypass the restriction.")
	}
	if available["tunnel_probe"] && available["tunnel_deploy"] {
		line := "For an authorized network path that needs a tunnel, inspect it with tunnel_probe and use tunnel_deploy for a managed tunnel. New networks still require the current task scope and approvals."
		if available["tunnel_teardown"] {
			line += " Release the tunnel with tunnel_teardown when finished."
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n[Managed session lifecycle]:\n- " + strings.Join(lines, "\n- ")
}
