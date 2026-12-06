package server

import (
	"strconv"
	"strings"
)

// Explicit names keep unknown credentials private, even when a key has no
// recognizable TOKEN/PASSWORD suffix or a credential happens to be numeric.
func publicMCPEnvValue(transport, name string, value any) bool {
	text, ok := value.(string)
	if transport != "stdio" || !ok || strings.ContainsAny(text, "\r\n\x00") {
		return false
	}
	switch name {
	case "NODE_EXTRA_CA_CERTS", "PLAYWRIGHT_MCP_EXECUTABLE_PATH", "PLAYWRIGHT_BROWSERS_PATH",
		"PUPPETEER_EXECUTABLE_PATH", "CHROME_PATH":
		return true
	case "JSHOOK_GUARD_RSS_MB", "JSHOOK_MAX_INSTANCES":
		_, err := strconv.ParseUint(text, 10, 64)
		return err == nil
	default:
		return false
	}
}
