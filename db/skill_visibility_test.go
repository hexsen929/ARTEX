package db

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

// skillRowState reports whether an (agent, skill) row exists and whether it is
// enabled. The distinction is the whole point of this file: seedBuiltinSkillVisibility
// is insert-if-absent, so "never seeded" and "explicitly turned off" must be
// different states. If turning a skill off removes the row, the next start sees
// "never seeded" and resurrects it.
func skillRowState(t *testing.T, d *DB, agentID int64, skill string) (exists, enabled bool) {
	t.Helper()
	err := d.QueryRow(`SELECT enabled FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, agentID, skill).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false
	}
	if err != nil {
		t.Fatalf("read skill visibility row (%d, %s): %v", agentID, skill, err)
	}
	return true, enabled
}

// TestSkillVisibilityOffIsNotResurrectedBySeed pins the behaviour the seed policy
// comment already claims: a toggle-off survives the next startup.
//
// The seeded map is api-recon -> {pentest, worker}; the agents it names are
// restored in cleanup so running this suite against a live dev database leaves no
// changed tool surface behind.
func TestSkillVisibilityOffIsNotResurrectedBySeed(t *testing.T) {
	const skill = "api-recon"
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	// Every agent the seed touches is restored on the way out, because the skill
	// delete-path subtest below clears rows for all of them at once. The restores and
	// the Close are ONE cleanup, in that order: t.Cleanup runs last-in-first-out, so a
	// separate Close registered after these restores would shut the pool first and every
	// restore would then fail silently against a closed connection — the test would pass
	// while leaving the database changed.
	type agentState struct {
		id    int64
		names []string
	}
	var states []agentState
	for _, key := range []string{"auto", "pentest", "worker"} {
		ag, err := d.GetAgentByKey(key)
		if err != nil || ag == nil {
			t.Fatalf("agent %q missing: %v", key, err)
		}
		orig, err := d.AgentSkillNames(ag.ID)
		if err != nil {
			t.Fatalf("read original visibility for %q: %v", key, err)
		}
		states = append(states, agentState{id: ag.ID, names: orig})
	}
	t.Cleanup(func() {
		for _, st := range states {
			if err := d.SetAgentSkillVisibility(st.id, st.names); err != nil {
				t.Errorf("restore skill visibility for agent %d: %v", st.id, err)
			}
		}
		d.Close()
	})

	worker, err := d.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent missing: %v", err)
	}

	// Baseline: the skill is visible, and seeding again is a no-op (control).
	if err := d.ToggleSkillVisibility(worker.ID, skill, true); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); !slices.Contains(names, skill) {
		t.Fatalf("baseline: %s should be visible to worker after seeding, got %v", skill, names)
	}

	// Toggle-off must leave a disabled row behind...
	if err := d.ToggleSkillVisibility(worker.ID, skill, false); err != nil {
		t.Fatal(err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); slices.Contains(names, skill) {
		t.Fatalf("after toggle-off %s is still visible: %v", skill, names)
	}
	exists, enabled := skillRowState(t, d, worker.ID, skill)
	if !exists {
		t.Fatalf("toggle-off deleted the %s row; an explicit off must be recorded, not erased "+
			"(otherwise the insert-if-absent seed cannot tell it apart from never-seeded)", skill)
	}
	if enabled {
		t.Fatalf("toggle-off left %s enabled=true", skill)
	}

	// ...and the next startup must respect it.
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after toggle-off: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); slices.Contains(names, skill) {
		t.Fatalf("seed resurrected %s for worker after an explicit toggle-off: %v", skill, names)
	}

	// Same for the bulk setter: "this agent sees no skills" is an explicit choice,
	// so clearing must survive the next seed as well.
	if err := d.ToggleSkillVisibility(worker.ID, skill, true); err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentSkillVisibility(worker.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after clear: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); len(names) != 0 {
		t.Fatalf("seed resurrected skills after SetAgentSkillVisibility(nil): %v", names)
	}

	// The skill-delete path is different on purpose: the skill is gone from disk, so
	// its rows go with it and a later re-install may seed it again as visible.
	if err := d.ToggleSkillVisibility(worker.ID, skill, true); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteSkillVisibility(skill); err != nil {
		t.Fatal(err)
	}
	if exists, _ := skillRowState(t, d, worker.ID, skill); exists {
		t.Fatalf("DeleteSkillVisibility left a %s row behind", skill)
	}
	if err := d.seedBuiltinSkillVisibility(); err != nil {
		t.Fatalf("seed after skill delete: %v", err)
	}
	if names, _ := d.AgentSkillNames(worker.ID); !slices.Contains(names, skill) {
		t.Fatalf("a deleted-then-seeded %s should be visible again, got %v", skill, names)
	}
}

func TestBuiltinSkillVisibilityHasRoleDefaults(t *testing.T) {
	want := map[string][]string{
		"api-security":            {"exploit", "pentest", "worker"},
		"bbot-recon":              {"auto", "pentest", "worker"},
		"chains-priv":             {"cloud", "exploit", "pentest", "worker", "worker.intranet"},
		"chains-recon":            {"pentest", "planner", "worker"},
		"codeaudit":               {"code_auditor", "pentest", "reverser", "worker"},
		"edr-bypass-re":           {"avevasion", "exploit", "pentest"},
		"patch-diff":              {"code_auditor", "pentest", "reverser"},
		"php2shell":               {"exploit", "pentest", "worker"},
		"playwright-cli":          {"payout_analyst"},
		"rea":                     {"reverser"},
		"redteam-reference":       {"avevasion", "auto", "cloud", "exploit", "mainagent", "pentest", "planner", "reverser", "worker"},
		"scopesentry":             {"mainagent", "pentest", "worker"},
		"third-party-code-review": {"auto", "avevasion", "cloud", "code_auditor", "exploit", "kb_curator", "mainagent", "pentest", "payout_analyst", "planner", "retester", "reverser", "verifier", "worker", "worker.intranet"},
	}
	for skill, wantAgents := range want {
		got, ok := builtinSkillVisibility[skill]
		if !ok {
			t.Errorf("%s has no default agent bindings", skill)
			continue
		}
		if len(got) != len(wantAgents) {
			t.Errorf("%s default agents = %v, want exactly %v", skill, got, wantAgents)
			continue
		}
		for _, agent := range wantAgents {
			if !slices.Contains(got, agent) {
				t.Errorf("%s is not bound to its relevant agent %s (got %v)", skill, agent, got)
			}
		}
	}
	if got, ok := builtinSkillVisibility["zz-probe"]; ok {
		t.Errorf("temporary probe skill must not be granted by default, got agents %v", got)
	}
	for skill, agents := range builtinSkillVisibilityV2 {
		defaults, ok := builtinSkillVisibility[skill]
		if !ok {
			t.Errorf("v2 grant %s is missing from the base defaults", skill)
			continue
		}
		for _, agent := range agents {
			if !slices.Contains(defaults, agent) {
				t.Errorf("v2 grant %s → %s is missing from the base defaults", skill, agent)
			}
		}
	}
}

func TestBuiltinSkillVisibilityV2GrantsOnceAndRespectsOptOut(t *testing.T) {
	const (
		skill      = "api-security"
		agentKey   = "worker"
		settingKey = "builtin_skill_visibility_v2_seeded"
	)
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	agent, err := d.GetAgentByKey(agentKey)
	if err != nil || agent == nil {
		d.Close()
		t.Fatalf("agent %q missing: %v", agentKey, err)
	}
	oldRowExists, oldRowEnabled := skillRowState(t, d, agent.ID, skill)
	oldSetting, oldSettingExists, err := d.GetSetting(settingKey)
	if err != nil {
		d.Close()
		t.Fatalf("read seed marker: %v", err)
	}
	t.Cleanup(func() {
		if oldRowExists {
			_, err := d.Exec(`INSERT INTO agent_skill_visibility(agent_id,skill_name,enabled) VALUES ($1,$2,$3)
ON CONFLICT (agent_id,skill_name) DO UPDATE SET enabled=EXCLUDED.enabled`, agent.ID, skill, oldRowEnabled)
			if err != nil {
				t.Errorf("restore original skill row: %v", err)
			}
		} else if _, err := d.Exec(`DELETE FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, agent.ID, skill); err != nil {
			t.Errorf("remove test skill row: %v", err)
		}
		if oldSettingExists {
			if err := d.SetSetting(settingKey, oldSetting); err != nil {
				t.Errorf("restore seed marker: %v", err)
			}
		} else if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, settingKey); err != nil {
			t.Errorf("remove test seed marker: %v", err)
		}
		d.Close()
	})

	if err := d.SetSetting(settingKey, "false"); err != nil {
		t.Fatalf("reset seed marker for test: %v", err)
	}
	if err := d.ToggleSkillVisibility(agent.ID, skill, false); err != nil {
		t.Fatalf("simulate old unchecked grant: %v", err)
	}
	if err := d.seedBuiltinSkillVisibilityV2(); err != nil {
		t.Fatalf("apply v2 skill defaults: %v", err)
	}
	if names, _ := d.AgentSkillNames(agent.ID); !slices.Contains(names, skill) {
		t.Fatalf("v2 migration did not apply the requested %s default to %s", skill, agentKey)
	}

	if err := d.ToggleSkillVisibility(agent.ID, skill, false); err != nil {
		t.Fatalf("simulate operator opt-out: %v", err)
	}
	if err := d.seedBuiltinSkillVisibilityV2(); err != nil {
		t.Fatalf("rerun v2 seed: %v", err)
	}
	if names, _ := d.AgentSkillNames(agent.ID); slices.Contains(names, skill) {
		t.Fatalf("v2 seed resurrected %s after an operator opt-out: %v", skill, names)
	}
}

func TestSeedV05SkillVisibilityDoesNotResurrectOperatorRevocation(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	agent, err := d.GetAgentByKey("pentest")
	if err != nil || agent == nil {
		t.Fatalf("pentest agent: %+v %v", agent, err)
	}
	const marker = "v05_domain_skill_visibility_v1"
	const name = "v05-fixture-domain-skill-1234abcd"
	previous, hadMarker, err := d.GetSetting(marker)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.Exec(`DELETE FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, agent.ID, name)
	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, marker)
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, agent.ID, name)
		if hadMarker {
			_ = d.SetSetting(marker, previous)
		} else {
			_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, marker)
		}
	})
	if err := d.SeedV05SkillVisibility(agent.ID, []string{name, name, "other-skill"}); err != nil {
		t.Fatal(err)
	}
	if names, err := d.AgentSkillNames(agent.ID); err != nil || !slices.Contains(names, name) {
		t.Fatalf("seeded V0.5 visibility missing: %v err=%v", names, err)
	}
	if err := d.ToggleSkillVisibility(agent.ID, name, false); err != nil {
		t.Fatal(err)
	}
	if err := d.SeedV05SkillVisibility(agent.ID, []string{name}); err != nil {
		t.Fatal(err)
	}
	if names, err := d.AgentSkillNames(agent.ID); err != nil || slices.Contains(names, name) {
		t.Fatalf("operator-revoked V0.5 skill was restored: %v err=%v", names, err)
	}
}

func TestSeedV05SkillVisibilityByAgentIsOneTimeAndPreservesOptOuts(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	worker, err := d.GetAgentByKey("worker")
	if err != nil || worker == nil {
		t.Fatalf("worker agent: %+v %v", worker, err)
	}
	codeAuditor, err := d.CreateAgent(fmt.Sprintf("v05role%d", time.Now().UnixNano()), "V0.5 code auditor fixture", "")
	if err != nil || codeAuditor == nil {
		t.Fatalf("create code auditor fixture: %+v %v", codeAuditor, err)
	}
	t.Cleanup(func() { _ = d.DeleteAgent(codeAuditor.Key) })
	const marker = "v05_domain_skill_visibility_roles_v1"
	const workerSkill = "v05-fixture-worker-role-1234abcd"
	const auditorSkill = "v05-fixture-auditor-role-2345bcde"
	const lateSkill = "v05-fixture-late-role-3456cdef"
	previous, hadMarker, err := d.GetSetting(marker)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range []struct {
		id   int64
		name string
	}{{worker.ID, workerSkill}, {codeAuditor.ID, auditorSkill}, {worker.ID, lateSkill}} {
		_, _ = d.Exec(`DELETE FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, pair.id, pair.name)
	}
	_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, marker)
	t.Cleanup(func() {
		for _, pair := range []struct {
			id   int64
			name string
		}{{worker.ID, workerSkill}, {codeAuditor.ID, auditorSkill}, {worker.ID, lateSkill}} {
			_, _ = d.Exec(`DELETE FROM agent_skill_visibility WHERE agent_id=$1 AND skill_name=$2`, pair.id, pair.name)
		}
		if hadMarker {
			_ = d.SetSetting(marker, previous)
		} else {
			_, _ = d.Exec(`DELETE FROM settings WHERE key=$1`, marker)
		}
	})
	if err := d.SeedV05SkillVisibilityByAgent(map[int64][]string{
		worker.ID:      {workerSkill, workerSkill, "not-v05"},
		codeAuditor.ID: {auditorSkill},
	}); err != nil {
		t.Fatal(err)
	}
	if names, err := d.AgentSkillNames(worker.ID); err != nil || !slices.Contains(names, workerSkill) {
		t.Fatalf("worker default binding missing: %v err=%v", names, err)
	}
	if names, err := d.AgentSkillNames(codeAuditor.ID); err != nil || !slices.Contains(names, auditorSkill) {
		t.Fatalf("code auditor default binding missing: %v err=%v", names, err)
	}
	if err := d.ToggleSkillVisibility(worker.ID, workerSkill, false); err != nil {
		t.Fatal(err)
	}
	if err := d.SeedV05SkillVisibilityByAgent(map[int64][]string{
		worker.ID: {workerSkill, lateSkill},
	}); err != nil {
		t.Fatal(err)
	}
	if names, err := d.AgentSkillNames(worker.ID); err != nil || slices.Contains(names, workerSkill) || slices.Contains(names, lateSkill) {
		t.Fatalf("role seed resurrected an opt-out or ran a second time: %v err=%v", names, err)
	}
}
