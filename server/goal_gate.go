package server

import (
	"errors"
	"regexp"
	"strings"
)

// Ambiguity gate (ouroboros take, #99): task context must name a concrete target
// and be long enough to carry a testable objective before any token is spent.
// The objective may be in the goal while its target is in the separate task
// description. A deliberately target-less task can opt out with [targetless].
var (
	goalMinLen = 80

	goalTargetlessRE = regexp.MustCompile(`\[targetless\]`)
	goalURLRE        = regexp.MustCompile(`(?i)\bhttps?://\S+`)
	goalDomainRE     = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9-]{1,61}\.[a-z]{2,}(:[0-9]+)?(/\S*)?\b`)
	goalIPv4RE       = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}(:\d+)?\b`)
	goalLocalhostRE  = regexp.MustCompile(`(?i)\blocalhost:[0-9]+\b`)
	goalPathRE       = regexp.MustCompile(`(?i)(^|\s)/[a-z0-9_-]+(/[a-z0-9_.-]+)+`)
)

// goalGateCheck returns a descriptive error when the objective is too ambiguous
// to dispatch workers against. The goal carries the minimum objective length;
// targetContext carries the optional task name and description. Order: explicit
// opt-out, goal length, then a target in either the goal or task context.
func goalGateCheck(goal string, targetContext ...string) error {
	g := strings.TrimSpace(goal)
	searchable := strings.Join(append(targetContext, g), "\n")
	if goalTargetlessRE.MatchString(searchable) {
		return nil
	}
	if len(g) < goalMinLen {
		return errors.New("task goal is too short (minimum 80 characters): name the target and success condition in the task name, description, or goal, or add [targetless] for target-less analysis")
	}
	if goalURLRE.MatchString(searchable) || goalDomainRE.MatchString(searchable) ||
		goalIPv4RE.MatchString(searchable) || goalLocalhostRE.MatchString(searchable) || goalPathRE.MatchString(searchable) {
		return nil
	}
	return errors.New("no target found in the task name, description, or goal: include the URL/host/IP/path under test, or add [targetless] for target-less analysis")
}
