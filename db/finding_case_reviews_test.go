package db

import (
	"context"
	"errors"
	"testing"
)

func TestFindingCaseReviewQueueSelectionVersionsAndStop(t *testing.T) {
	d, task, ids := caseTestDB(t)
	review, err := d.CreateFindingCaseReview(t.Context(), task.ID, ids[:2])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.CreateFindingCaseReview(t.Context(), task.ID, ids[:2]); !errors.Is(err, ErrFindingCaseReviewBusy) {
		t.Fatal("duplicate queue admitted", err)
	}
	if _, err = d.Exec(`UPDATE tasks SET paused=true,status='paused' WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.QueueTaskArchive(task.ID); !errors.Is(err, ErrFindingCaseReviewBusy) {
		t.Fatal("active review allowed archive", err)
	}
	claim, err := d.ClaimFindingCaseReview(t.Context())
	if err != nil || claim == nil || claim.ConversationID != review.ConversationID || claim.State != "running" {
		t.Fatal(claim, err)
	}
	if _, err = d.ValidateFindingCaseReview(t.Context(), review.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`UPDATE findings SET verification_note='changed observed evidence' WHERE id=$1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ValidateFindingCaseReview(t.Context(), review.ConversationID); !errors.Is(err, ErrFindingCaseReviewScope) {
		t.Fatal("changed source accepted", err)
	}
	ctx := WithFindingReviewScope(context.Background(), review.ConversationID)
	if _, err = d.MergeFindingCase(ctx, task.ID, ids[:2], "fixture", "common handler", "reporter"); !errors.Is(err, ErrFindingCaseReviewScope) {
		t.Fatal("changed source write accepted", err)
	}
	if err = d.FinishFindingCaseReview(t.Context(), review.ConversationID, "stopped", "fixture stop"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ValidateFindingCaseReview(t.Context(), review.ConversationID); !errors.Is(err, ErrFindingCaseReviewScope) {
		t.Fatal("stopped review usable", err)
	}
}
