package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
	"testing"
)

func TestFindingCaseReviewExactSelectionReadsAndSealedConclusion(t *testing.T) {
	s, _, prefix := pocTestServer(t)
	task, err := s.m.pg.CreateTask(prefix, "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteTask(task.ID)
	defer s.m.pg.DeleteFindingsByTask(task.ID)
	ids := []int64{}
	for range 3 {
		id, err := s.m.pg.AddFinding(task.ID, 0, "fixture", "saved fixture", "low", "synthetic", "observed output", "fixture", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	row, err := s.m.pg.CreateFindingCaseReview(t.Context(), task.ID, ids[:2])
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.m.pg.ClaimFindingCaseReview(t.Context())
	if err != nil || claim == nil {
		t.Fatal(claim, err)
	}
	ctx := db.WithFindingReviewScope(intercept.WithConvID(context.Background(), row.ConversationID), row.ConversationID)
	if _, err = s.performFindingCaseTool(ctx, "get_finding_record", findingCaseRequest{FindingID: json.RawMessage(fmt.Sprint(ids[2]))}); err == nil {
		t.Fatal("unselected finding readable")
	}
	conclusion := findingReviewConclusion{Summary: "different handlers", Decisions: []findingReviewDecision{{FindingID: ids[0], Verdict: "independent", Reason: "different handler", RootCauseEvidence: "saved handler A"}, {FindingID: ids[1], Verdict: "independent", Reason: "different handler", RootCauseEvidence: "saved handler B"}}}
	if err = s.saveFindingReviewConclusion(ctx, row.ConversationID, conclusion); err == nil {
		t.Fatal("unread findings accepted")
	}
	for _, id := range ids[:2] {
		if _, err = s.performFindingCaseTool(ctx, "get_finding_record", findingCaseRequest{FindingID: json.RawMessage(fmt.Sprint(id))}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.saveFindingReviewConclusion(ctx, row.ConversationID, conclusion); err != nil {
		t.Fatal(err)
	}
	if err = s.validateFindingReviewCompletion(row.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.performFindingCaseTool(ctx, "get_finding_record", findingCaseRequest{FindingID: json.RawMessage(fmt.Sprint(ids[0]))}); err == nil {
		t.Fatal("sealed review still usable")
	}
	if err = s.m.pg.FinishFindingCaseReview(t.Context(), row.ConversationID, "done", ""); err != nil {
		t.Fatal(err)
	}
}
func TestFindingCaseReviewCannotExpandIntoUnselectedFolder(t *testing.T) {
	s, _, prefix := pocTestServer(t)
	task, err := s.m.pg.CreateTask(prefix, "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteTask(task.ID)
	defer s.m.pg.DeleteFindingsByTask(task.ID)
	ids := []int64{}
	for range 3 {
		id, err := s.m.pg.AddFinding(task.ID, 0, "fixture", "saved fixture", "low", "synthetic", "observed output", "fixture", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, err = s.m.pg.MergeFindingCase(t.Context(), task.ID, ids[1:], "existing folder", "common handler", "human"); err != nil {
		t.Fatal(err)
	}
	row, err := s.m.pg.CreateFindingCaseReview(t.Context(), task.ID, ids[:2])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.m.pg.ClaimFindingCaseReview(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx := db.WithFindingReviewScope(intercept.WithConvID(t.Context(), row.ConversationID), row.ConversationID)
	raw, _ := json.Marshal(ids[:2])
	var refs []json.RawMessage
	_ = json.Unmarshal(raw, &refs)
	a := findingCaseRequest{TaskID: json.RawMessage(fmt.Sprint(task.ID)), IDs: refs, Title: "expanded folder", Reason: "synthetic"}
	if _, err = s.performFindingCaseTool(ctx, "merge_finding_records", a); err == nil {
		t.Fatal("selection expanded into unselected original finding")
	}
}
