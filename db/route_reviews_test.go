package db

import (
	"encoding/json"
	"testing"
)

func TestRouteExhaustionNeedsTaskBoundIndependentRecheck(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTask("route review fixture", "review one route", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()
	store := d.Exploration(task.ExplorationID)
	factID, err := store.AddNode(KindFact, map[string]any{"summary": "executor route matrix"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	matrix := json.RawMessage(`{"route_key":"api:/v1/users","total_steps":5,"tested_steps":5,"rows":[]}`)
	candidate, err := store.CreateRouteReviewCandidate(t.Context(), factID, 77, "api:/v1/users", matrix)
	if err != nil || candidate == nil || candidate.Status != "pending" {
		t.Fatalf("candidate=%+v err=%v", candidate, err)
	}
	claimed, err := d.ClaimRouteReviewDispatches(t.Context(), 8)
	if err != nil || len(claimed) != 1 || claimed[0].ID != candidate.ID || claimed[0].Status != "running" {
		t.Fatalf("claimed=%+v err=%v", claimed, err)
	}
	if again, err := d.ClaimRouteReviewDispatches(t.Context(), 8); err != nil || len(again) != 0 {
		t.Fatalf("recent candidate was dispatched twice: %+v err=%v", again, err)
	}

	wrong, err := d.CreateConversation("planner", "wrong role fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteConversation(wrong.ID) }()
	if _, err := d.Exec(`INSERT INTO task_expert_conversations(conversation_id,task_id,agent_key) VALUES($1,$2,'planner')`, wrong.ID, task.ID); err != nil {
		t.Fatal(err)
	}
	attempts := []RouteReviewAttempt{
		{Variant: "v1", Identity: "anonymous", Method: "GET", Status: 404, Evidence: "not found"},
		{Variant: "v2", Identity: "member", Method: "POST", Status: 404, Evidence: "not found"},
		{Variant: "v3", Identity: "admin", Method: "OPTIONS", Status: 404, Evidence: "not found"},
	}
	if _, err := d.RecordRouteReview(t.Context(), task.ExplorationID, candidate.ID, wrong.ID, "confirmed_exhausted", attempts, "all variants were negative", "independent evidence"); err == nil {
		t.Fatal("non-arbiter conversation confirmed route exhaustion")
	}

	arbiter, err := d.CreateConversation(RouteRecheckArbiterAgentKey, "arbiter fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteConversation(arbiter.ID) }()
	if _, err := d.Exec(`INSERT INTO task_expert_conversations(conversation_id,task_id,agent_key) VALUES($1,$2,$3)`, arbiter.ID, task.ID, RouteRecheckArbiterAgentKey); err != nil {
		t.Fatal(err)
	}
	for _, evidence := range []string{"not found variant one", "not found variant two", "not found variant three"} {
		if _, err := d.Exec(`INSERT INTO conversation_activities(conversation_id,worker,kind,summary,detail) VALUES($1,$2,'tool_result',$3,$3)`, arbiter.ID, RouteRecheckArbiterAgentKey, evidence); err != nil {
			t.Fatal(err)
		}
	}
	attempts[0].Evidence = "not found variant one"
	attempts[1].Evidence = "not found variant two"
	attempts[2].Evidence = "not found variant three"
	withAbnormal := append([]RouteReviewAttempt(nil), attempts...)
	withAbnormal[0].Status = 429
	withAbnormal[1].Status = 500
	if _, err := d.RecordRouteReview(t.Context(), task.ExplorationID, candidate.ID, arbiter.ID, "confirmed_exhausted", withAbnormal, "all variants were negative", "independent evidence"); err == nil {
		t.Fatal("two abnormal responses confirmed route exhaustion")
	}
	confirmed, err := d.RecordRouteReview(t.Context(), task.ExplorationID, candidate.ID, arbiter.ID, "confirmed_exhausted", attempts, "all three variants were negative", "each route attempt returned 404")
	if err != nil || confirmed == nil || confirmed.Status != "confirmed_exhausted" {
		t.Fatalf("confirmed review=%+v err=%v", confirmed, err)
	}
	if ok, err := store.HasConfirmedRouteReview(77, "api:/v1/users"); err != nil || !ok {
		t.Fatalf("route review lookup ok=%v err=%v", ok, err)
	}
	if ok, err := store.HasConfirmedRouteReviewForFact(factID); err != nil || !ok {
		t.Fatalf("fact route review lookup ok=%v err=%v", ok, err)
	}
}
