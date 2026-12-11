package db

import (
	"fmt"
	"testing"
	"time"
)

func TestCreateTaskStoresAgentLLMProfilesAtomically(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()

	suffix := time.Now().UnixNano()
	workerID, err := d.SaveProfile(&LLMProfile{Name: fmt.Sprintf("create role worker %d", suffix), Format: "openai", Model: "worker-model", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	plannerID, err := d.SaveProfile(&LLMProfile{Name: fmt.Sprintf("create role planner %d", suffix), Format: "openai", Model: "planner-model", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.DeleteProfile(workerID)
		_ = d.DeleteProfile(plannerID)
	})

	roles := TaskAgentLLMProfiles{"worker": workerID, "planner": 0}
	task, err := d.CreateTaskWithOptions("task creation role config", "goal", TaskCreateOptions{
		LLMProfileIDs:    []int64{plannerID},
		AgentLLMProfiles: roles,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	if task.AgentLLMProfiles["worker"] != workerID || task.AgentLLMProfiles["planner"] != 0 {
		t.Fatalf("created task role settings = %+v", task.AgentLLMProfiles)
	}
	loaded, err := d.GetTask(task.ID)
	if err != nil || loaded == nil {
		t.Fatalf("reload task = %+v, %v", loaded, err)
	}
	if loaded.AgentLLMProfiles["worker"] != workerID || loaded.AgentLLMProfiles["planner"] != 0 {
		t.Fatalf("persisted role settings = %+v", loaded.AgentLLMProfiles)
	}

	if _, err := d.CreateTaskWithOptions("invalid task role config", "goal", TaskCreateOptions{
		AgentLLMProfiles: TaskAgentLLMProfiles{"worker": workerID, "unknown": plannerID},
	}); err == nil {
		t.Fatal("unsupported task role was accepted")
	}
	if _, err := d.CreateTaskWithOptions("missing task role profile", "goal", TaskCreateOptions{
		AgentLLMProfiles: TaskAgentLLMProfiles{"worker": 1<<62 - 1},
	}); err == nil {
		t.Fatal("missing role profile was accepted")
	}
}

func TestTaskAgentLLMMigrationPreservesExistingTaskAndBinding(t *testing.T) {
	dsn := scratchDSN(t, "task_agent_llm")
	d, err := openWithMigrations(dsn, findingCheckMigrationPrefix(t, "0041_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if d != nil {
			d.Close()
		}
	})
	profileID, err := d.SaveProfile(&LLMProfile{Name: "synthetic role migration", Format: "openai", Model: "synthetic", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetAgentLLMProfile("worker", &profileID); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTask("synthetic preserved task", "synthetic goal", &profileID, 1200, 600)
	if err != nil {
		t.Fatal(err)
	}
	var before string
	if err := d.QueryRow(`SELECT to_jsonb(tasks)::text FROM tasks WHERE id=$1`, task.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var after string
	if err := d.QueryRow(`SELECT (to_jsonb(tasks)-'agent_llm_profiles')::text FROM tasks WHERE id=$1`, task.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("task fields changed during additive role migration")
	}
	got, err := d.GetTask(task.ID)
	if err != nil || len(got.AgentLLMProfiles) != 0 {
		t.Fatalf("existing task did not inherit defaults: %+v %v", got, err)
	}
	worker, err := d.GetAgentByKey("worker")
	if err != nil || worker.LLMProfileID == nil || *worker.LLMProfileID != profileID {
		t.Fatal("Agent binding changed during task migration")
	}
	roles := TaskAgentLLMProfiles{"worker": profileID, "mainagent": 0}
	if err := d.ReplaceTaskLLMSettings(task.ID, []int64{profileID}, 0, nil, &roles); err != nil {
		t.Fatal(err)
	}
	ledger := readApplied(t, d)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	got, err = d.GetTask(task.ID)
	if err != nil || got.AgentLLMProfiles["worker"] != profileID {
		t.Fatalf("reopen lost role config: %+v %v", got, err)
	}
	if id, ok := got.AgentLLMProfiles["mainagent"]; !ok || id != 0 {
		t.Fatal("reopen lost explicit task-chain selection")
	}
	afterLedger := readApplied(t, d)
	if len(ledger) != len(afterLedger) || !ledger[len(ledger)-1].appliedAt.Equal(afterLedger[len(afterLedger)-1].appliedAt) {
		t.Fatal("reopen reapplied the role migration")
	}
}
