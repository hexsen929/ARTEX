package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
)

func TestCreateTaskAcceptsTaskAgentLLMProfiles(t *testing.T) {
	g := newGateServer(t)
	workerID, err := g.m.PG().SaveProfile(&db.LLMProfile{
		Name: fmt.Sprintf("create-worker-%d", time.Now().UnixNano()), Format: "openai", Model: "worker-model", APIKey: "test-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	chainID, err := g.m.PG().SaveProfile(&db.LLMProfile{
		Name: fmt.Sprintf("create-chain-%d", time.Now().UnixNano()), Format: "openai", Model: "chain-model", APIKey: "test-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = g.m.PG().DeleteProfile(workerID)
		_ = g.m.PG().DeleteProfile(chainID)
	})

	payload, err := json.Marshal(map[string]any{
		"description":        "task role model create test",
		"goal":               gateTestGoal,
		"llm_profile_ids":    []int64{chainID},
		"agent_llm_profiles": db.TaskAgentLLMProfiles{"worker": workerID, "planner": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	code, body := g.do(t, http.MethodPost, "/api/tasks", string(payload))
	id, _ := body["id"].(string)
	if code != http.StatusCreated || id == "" {
		t.Fatalf("create task: HTTP %d: %v", code, body)
	}
	g.cleanupTask(t, id)
	task, ok := g.m.Task(id)
	if !ok {
		t.Fatal("created task is not registered in the manager")
	}
	if task.AgentLLMProfiles["worker"] != workerID || task.AgentLLMProfiles["planner"] != 0 {
		t.Fatalf("manager task roles = %+v", task.AgentLLMProfiles)
	}
	stored, err := g.m.PG().GetTask(mustTaskNum(t, id))
	if err != nil || stored == nil || stored.AgentLLMProfiles["worker"] != workerID || stored.AgentLLMProfiles["planner"] != 0 {
		t.Fatalf("stored task roles = %+v, %v", stored, err)
	}
	worker, err := g.s.resolveTaskRoleLLM(task, "worker")
	if err != nil || worker.ProfileID == nil || *worker.ProfileID != workerID {
		t.Fatalf("worker route = %+v, %v; want profile %d", worker, err, workerID)
	}
	planner, err := g.s.resolveTaskRoleLLM(task, "planner")
	if err != nil || planner.ProfileID == nil || *planner.ProfileID != chainID {
		t.Fatalf("planner route = %+v, %v; want task chain profile %d", planner, err, chainID)
	}

	for _, invalid := range []string{
		`{"description":"bad role","goal":"` + gateTestGoal + `","agent_llm_profiles":{"auto":` + fmt.Sprint(workerID) + `}}`,
		`{"description":"bad profile","goal":"` + gateTestGoal + `","agent_llm_profiles":{"worker":4611686018427387903}}`,
	} {
		if status, response := g.do(t, http.MethodPost, "/api/tasks", invalid); status != http.StatusBadRequest {
			t.Fatalf("invalid task LLM roles accepted: HTTP %d: %v", status, response)
		}
	}
}

func TestTaskAgentLLMIsolationPrecedenceAndSettings(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	defer m.Close()
	ids := []int64{}
	for i := 0; i < 3; i++ {
		id, err := m.pg.SaveProfile(&db.LLMProfile{Name: fmt.Sprintf("task-role-%d-%d", time.Now().UnixNano(), i), Format: "openai", Model: fmt.Sprintf("model-%d", i), APIKey: "test-key", ContextWindowK: 32 * (i + 1), MaxTokens: 100 + i, Streaming: i != 2})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		defer m.pg.DeleteProfile(id)
	}
	old, err := m.pg.GetAgentByKey("worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.pg.SetAgentLLMProfile("worker", &ids[0]); err != nil {
		t.Fatal(err)
	}
	defer m.pg.SetAgentLLMProfile("worker", old.LLMProfileID)
	tasks := []*Task{}
	for i := 0; i < 2; i++ {
		task, err := m.CreateTaskWithOptions("synthetic role isolation", "test", db.TaskCreateOptions{LLMProfileIDs: []int64{ids[1]}})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.SetTaskPaused(task.ID, true); err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, task)
		defer m.DeleteTask(task.ID, DeleteTaskOptions{})
	}
	s := newAdmissionTestServer(m, nil)
	s.provByProfile = map[int64]*provEntry{}
	// Terminal tasks remain editable, but never reopen finished worker intents.
	if err := m.pg.SetStatus(mustTaskNum(t, tasks[0].ID), "done"); err != nil {
		t.Fatal(err)
	}
	roles := db.TaskAgentLLMProfiles{"worker": ids[2], "planner": 0, "mainagent": ids[0]}
	update := func(extra map[string]any) *httptest.ResponseRecorder {
		body := map[string]any{"llm_profile_ids": []int64{ids[1]}}
		for key, value := range extra {
			body[key] = value
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPut, "/api/tasks/1/llm", bytes.NewReader(raw))
		req.SetPathValue("id", tasks[0].ID)
		rec := httptest.NewRecorder()
		s.updateTaskLLMProfiles(rec, req)
		return rec
	}
	if rec := update(map[string]any{"agent_llm_profiles": roles}); rec.Code != 200 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	for key, want := range map[string]int64{"worker": ids[2], "planner": ids[1], "mainagent": ids[0]} {
		runtime := &taskLLMRuntime{s: s, taskID: tasks[0].ID, agentKey: key}
		sel, err := runtime.currentFor(withLLMProfilePin(context.Background(), ids[1]))
		if err != nil || sel.healthProfileID != want {
			t.Fatalf("%s selection=%+v err=%v", key, sel, err)
		}
		resolved, err := s.resolveTaskRoleLLM(tasks[0], key)
		if err != nil || resolved.ProfileID == nil || *resolved.ProfileID != want {
			t.Fatalf("%s resolution=%+v err=%v", key, resolved, err)
		}
		cfg, ok := s.loadProfileConfig(want)
		if !ok || runtime.maxTokens() != cfg.MaxTokens || runtime.nonStreaming() == cfg.Stream || runtime.CompactionWindow() != cfg.CompactionWindow() {
			t.Fatalf("%s settings do not match selected model", key)
		}
	}
	other := &taskLLMRuntime{s: s, taskID: tasks[1].ID, agentKey: "worker"}
	sel, err := other.currentFor(context.Background())
	if err != nil || sel.healthProfileID != ids[0] {
		t.Fatalf("other task binding changed: %+v %v", sel, err)
	}
	if !s.taskRuntimeAvailable(tasks[0], "worker", "planner", "mainagent") {
		t.Fatal("overridden task unavailable")
	}
	// Legacy clients preserve overrides; malformed edits leave both chain and roles untouched.
	if rec := update(nil); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	for _, invalid := range []db.TaskAgentLLMProfiles{{"auto": ids[0]}, {"worker": -1}, {"worker": 9223372036854770000}} {
		if rec := update(map[string]any{"agent_llm_profiles": invalid}); rec.Code != 400 {
			t.Fatalf("invalid override accepted: %s", rec.Body.String())
		}
	}
	reloaded, err := m.pg.GetTask(mustTaskNum(t, tasks[0].ID))
	if err != nil || !reflect.DeepEqual(reloaded.AgentLLMProfiles, roles) {
		t.Fatalf("reload=%+v err=%v", reloaded, err)
	}
	listed, err := m.pg.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range listed {
		if row.ID == reloaded.ID && !reflect.DeepEqual(row.AgentLLMProfiles, roles) {
			t.Fatal("task list lost role settings")
		}
	}
	// Deleting an explicitly selected model must not silently use the global binding.
	if err := m.pg.DeleteProfile(ids[2]); err != nil {
		t.Fatal(err)
	}
	s.provCacheMu.Lock()
	delete(s.provByProfile, ids[2])
	s.provCacheMu.Unlock()
	if _, err := (&taskLLMRuntime{s: s, taskID: tasks[0].ID, agentKey: "worker"}).currentFor(context.Background()); err == nil {
		t.Fatal("deleted explicit profile fell through")
	}
	if s.taskRuntimeAvailable(tasks[0], "worker") {
		t.Fatal("deleted explicit profile reported ready")
	}
	if rec := update(map[string]any{"agent_llm_profiles": db.TaskAgentLLMProfiles{"worker": 0}}); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	sel, err = (&taskLLMRuntime{s: s, taskID: tasks[0].ID, agentKey: "worker"}).currentFor(context.Background())
	if err != nil || sel.profileID != ids[1] {
		t.Fatalf("task-chain override did not bypass Agent binding: %+v %v", sel, err)
	}
	if rec := update(map[string]any{"agent_llm_profiles": db.TaskAgentLLMProfiles{}}); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	sel, err = (&taskLLMRuntime{s: s, taskID: tasks[0].ID, agentKey: "worker"}).currentFor(context.Background())
	if err != nil || sel.healthProfileID != ids[0] {
		t.Fatalf("reset did not restore Agent settings: %+v %v", sel, err)
	}
}

func mustTaskNum(t *testing.T, id string) int64 {
	t.Helper()
	n, err := parseTaskID(id)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTaskAgentLLMSnapshotsRejectStaleAndDoNotAlias(t *testing.T) {
	task := &Task{}
	row := &db.Task{LLMChainRevision: 2, AgentLLMProfiles: db.TaskAgentLLMProfiles{"worker": 12}}
	if !task.setLLMStateFromPG(row) {
		t.Fatal("new state rejected")
	}
	row.AgentLLMProfiles["worker"] = 99
	state := task.llmStateSnapshot()
	state.AgentProfiles["worker"] = 98
	if task.llmStateSnapshot().AgentProfiles["worker"] != 12 {
		t.Fatal("snapshot aliases caller state")
	}
	row.LLMChainRevision = 1
	if task.setLLMStateFromPG(row) || task.llmStateSnapshot().AgentProfiles["worker"] != 12 {
		t.Fatal("stale state overwrote task override")
	}
}
