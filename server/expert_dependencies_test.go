package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestExpertDependenciesInspectActualRuntimeEnablementBindingAndSkills(t *testing.T) {
	v := expertTemplate{Key: "fixture", Tools: []string{"absent", "disabled", "catalog_only", "unbound", "optional"}, OptionalTools: []string{"optional"}, Skills: []string{"missing-skill"}}
	catalog := map[string]*db.Tool{
		"disabled": {Key: "disabled", Enabled: false}, "catalog_only": {Key: "catalog_only", Enabled: true},
		"unbound": {Key: "unbound", Enabled: true},
	}
	d := inspectExpertDependencies(v, catalog, map[string]bool{"disabled": true, "unbound": true}, nil, true, nil)
	if d.Ready || !slices.Contains(d.MissingTools, "absent") || !slices.Contains(d.DisabledTools, "disabled") || !slices.Contains(d.UnavailableRuntimeTools, "catalog_only") || !slices.Contains(d.UnboundTools, "unbound") || len(d.MissingSkills) != 1 || !slices.Contains(d.OptionalUnavailableTools, "optional") {
		t.Fatal(d)
	}
	v = expertTemplate{Key: "fixture", Tools: []string{"unbound", "optional"}, OptionalTools: []string{"optional"}}
	d = inspectExpertDependencies(v, catalog, map[string]bool{"unbound": true}, nil, false, nil)
	if !d.Ready {
		t.Fatal("pre-install binding and optional capture are not required dependencies", d)
	}
}

func TestExpertDependenciesRequireInstalledRoleSkillVisibility(t *testing.T) {
	v := expertTemplate{Key: "fixture", Skills: []string{"present", "absent"}}
	d := inspectExpertDependencies(v, nil, nil, map[string]bool{"present": true}, true, nil)
	if d.Ready || !slices.Equal(d.MissingSkills, []string{"absent"}) || !slices.Equal(d.UnboundSkills, []string{"present"}) {
		t.Fatal("disk presence must not imply role visibility", d)
	}
	v.Skills = []string{"present"}
	for _, installed := range []bool{false, true} {
		d = inspectExpertDependencies(v, nil, nil, map[string]bool{"present": true}, installed, map[string]bool{"present": true})
		if !d.Ready || len(d.UnboundSkills) != 0 {
			t.Fatal("available visible skill was rejected", d)
		}
	}
	d = inspectExpertDependencies(v, nil, nil, map[string]bool{"present": true}, false, nil)
	if !d.Ready {
		t.Fatal("uninstalled role cannot have a missing visibility binding", d)
	}
}

func TestExpertPromptsDeclarePreviouslyUnboundDependenciesAndKBContract(t *testing.T) {
	var defs []expertTemplate
	if err := json.Unmarshal(expertDefinitions, &defs); err != nil {
		t.Fatal(err)
	}
	required := map[string][]string{
		"exploit":      {"add_credential", "list_credentials", "credential_reuse_plan", "stage_share", "generate_webshell", "tunnel_deploy", "tunnel_list", "tunnel_probe"},
		"cloud":        {"add_credential", "list_credentials", "credential_reuse_plan", "tunnel_deploy", "tunnel_probe"},
		"avevasion":    {"get_task_worker_trace", "stage_share", "generate_webshell", "tunnel_list", "tunnel_probe"},
		"reverser":     {"get_task_worker_trace", "add_credential", "stage_share"},
		"code_auditor": {"stage_share"}, "kb_curator": {"kb_get", "kb_update"},
	}
	for _, v := range defs {
		seen := map[string]bool{}
		for _, tool := range v.Tools {
			if seen[tool] {
				t.Fatal("duplicate tool", v.Key, tool)
			}
			seen[tool] = true
		}
		for _, tool := range required[v.Key] {
			if !seen[tool] {
				t.Fatal("prompt dependency not bound", v.Key, tool)
			}
		}
		if v.Key == "kb_curator" {
			if strings.Contains(v.Prompt, "kb_add 同 code 会合并") || !strings.Contains(v.Prompt, "expected_updated_at") || !strings.Contains(v.Prompt, "existing_preserved") {
				t.Fatal("curator still promises implicit overwrites")
			}
		}
	}
}
