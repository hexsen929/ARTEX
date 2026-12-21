package intercept

import (
	"context"
	"encoding/json"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// CheckActionPolicy is shared by hooks, rendered custom tools, WebFetch and
// redirect checks. Errors are returned as tool errors so the model can correct
// its request or wait for approval in the current conversation.
func CheckActionPolicy(ctx context.Context, tool string, input []byte, rawURL, method string) error {
	scope, ok := TargetScopeFromContext(ctx)
	if !ok || scope.ActionPolicy == nil {
		return nil
	}
	return scope.ActionPolicy(ctx, tool, input, rawURL, method)
}

type ActionAssessment struct {
	Network       bool     `json:"network"`
	RequiredLevel int      `json:"required_level"`
	Method        string   `json:"method,omitempty"`
	Targets       []Target `json:"targets,omitempty"`
	Reason        string   `json:"reason,omitempty"`
}

var actionNetworkPattern = regexp.MustCompile(`(?i)\b(curl|wget|httpx|nuclei|nmap|naabu|masscan|ffuf|gobuster|feroxbuster|dirsearch|katana|gospider|subfinder|dnsx|sqlmap|dalfox|hydra|medusa|patator|requests\.(get|post|request)|urllib\.request|http\.client|fetch\s*\(|net\.Dial|socket\.connect)\b`)
var actionMutatingPattern = regexp.MustCompile(`(?i)(--data(?:-raw|-binary|-urlencode)?\b|(?:^|\s)-d(?:\s|')|(?:^|\s)-F\s|--upload-file\b|requests\.(post|put|patch|delete)\b)`)
var actionMethodPattern = regexp.MustCompile(`(?i)(?:--request\s+|(?:^|\s)-X\s*)(GET|HEAD|OPTIONS|POST|PUT|PATCH|DELETE)\b`)
var actionBulkPattern = regexp.MustCompile(`(?i)\b(nuclei|nmap|naabu|ffuf|gobuster|feroxbuster|dirsearch|katana|gospider|httpx|subfinder|dnsx)\b`)
var actionHighPattern = regexp.MustCompile(`(?i)\b(masscan|sqlmap|hydra|medusa|patator)\b|--os-shell\b|--os-pwn\b|--password-spray\b|--brute\b|--flood\b`)

func AssessAction(tool string, input []byte, rawURL, method string) ActionAssessment {
	a := ActionAssessment{RequiredLevel: 1, Method: strings.ToUpper(strings.TrimSpace(method))}
	if a.Method == "" {
		a.Method = "GET"
	}
	a.Targets = ExtractTargets(tool, input)
	if rawURL != "" {
		if target, ok := NormalizeTarget(rawURL); ok {
			a.Targets = append(a.Targets, target)
		}
	}
	// Domain tools only persist metadata. Their URLs are evidence, not actions.
	if rawURL == "" && isNoTargetTool(tool) {
		return a
	}
	var fields map[string]any
	_ = json.Unmarshal(input, &fields)
	command, _ := fields["command"].(string)
	for _, key := range []string{"method", "http_method"} {
		if value, ok := fields[key].(string); ok && value != "" {
			a.Method = strings.ToUpper(value)
		}
	}
	name := strings.ToLower(filepath.Base(tool))
	if rawURL != "" {
		if u, err := url.Parse(rawURL); err == nil {
			a.Network = u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ws" || u.Scheme == "wss"
		}
	}
	a.Network = a.Network || len(a.Targets) > 0 || name == "webfetch" || actionNetworkPattern.MatchString(command)
	if !a.Network {
		return a
	}
	if m := actionMethodPattern.FindStringSubmatch(command); len(m) > 1 {
		a.Method = strings.ToUpper(m[1])
	}
	if actionMutatingPattern.MatchString(command) && a.Method == "GET" {
		a.Method = "POST"
	}
	if a.Method != "GET" && a.Method != "HEAD" && a.Method != "OPTIONS" {
		a.RequiredLevel = 2
		a.Reason = "state-changing network request"
	}
	if actionBulkPattern.MatchString(command) || len(a.Targets) > 4 {
		a.RequiredLevel = max(a.RequiredLevel, 2)
		a.Reason = "automated discovery or multiple targets"
	}
	if actionHighPattern.MatchString(command) {
		a.RequiredLevel = 3
		a.Reason = "high-intensity network operation"
	}
	if a.Reason == "" {
		a.Reason = "read-only network request"
	}
	return a
}

func isNoTargetTool(name string) bool { return noTargetTools[name] }

func (s TargetScope) CurrentNoiseLevel() int {
	if s.NoiseLevelNow != nil {
		return s.NoiseLevelNow()
	}
	return s.NoiseLevel
}
func RecordTargetObservation(ctx context.Context, host string, status int, body string) {
	s, ok := TargetScopeFromContext(ctx)
	if !ok {
		return
	}
	if s.RecordTargetObservation != nil {
		s.RecordTargetObservation(ctx, host, status, body)
		return
	}
	if s.RecordTargetSignal != nil {
		s.RecordTargetSignal(ctx, host, status)
	}
}
