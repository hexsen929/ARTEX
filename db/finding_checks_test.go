package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

func independentCheckDB(t *testing.T) (*DB, int64) {
	t.Helper()
	d, fid := retestDB(t)
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM conversations WHERE id IN (SELECT conversation_id FROM finding_checks WHERE finding_id=$1)`, fid)
	})
	return d, fid
}

func TestIndependentCheckAtomicDedupSnapshotAndScopedResult(t *testing.T) {
	d, fid := independentCheckDB(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	createdCount := 0
	var id int64
	for range 8 {
		wg.Go(func() {
			check, conv, created, err := d.CreateFindingCheck(t.Context(), fid, FindingCheckKindVerify)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if id != 0 && id != check.ID {
				t.Error("duplicate active verification", id, check.ID)
			}
			id = check.ID
			if created {
				createdCount++
				if conv == nil {
					t.Error("created without independent conversation")
				}
			}
		})
	}
	wg.Wait()
	if createdCount != 1 {
		t.Fatal("duplicate verification dispatch", createdCount)
	}
	history, err := d.ListFindingChecks(fid)
	if err != nil || len(history) != 1 || history[0].Snapshot != nil {
		t.Fatal(history, err)
	}
	conv := *history[0].ConversationID
	full, err := d.FindingCheckForConversation(t.Context(), conv)
	var snapshot map[string]json.RawMessage
	if err != nil || json.Unmarshal(full.Snapshot, &snapshot) != nil || len(snapshot["finding"]) == 0 || !strings.Contains(string(full.Snapshot), "original evidence") {
		t.Fatal(full, err)
	}
	if err := d.RecordFindingCheckResult(t.Context(), conv, "verified", "summary", "independent proof"); !errors.Is(err, ErrCheckNotRunning) {
		t.Fatal("pending check accepted result", err)
	}
	if started, err := d.StartFindingCheck(t.Context(), id); err != nil || !started {
		t.Fatal(started, err)
	}
	for range 2 {
		if err := d.RecordFindingCheckResult(t.Context(), conv, "verified", "summary", "independent proof"); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.RecordFindingCheckResult(t.Context(), conv, "false_positive", "different", "proof"); !errors.Is(err, ErrCheckNotRunning) {
		t.Fatal("overwrote conclusion", err)
	}
	if err := d.RecordFindingCheckResult(t.Context(), 0, "verified", "summary", "proof"); !errors.Is(err, ErrCheckNotRunning) {
		t.Fatal("unscoped write accepted", err)
	}
	if err := d.FinishFindingCheck(id, "completed", ""); err != nil {
		t.Fatal(err)
	}
	f, _ := d.GetFinding(fid)
	if f.Status != FindingConfirmed || f.VerificationStatus != VerificationVerified || f.Evidence != "original evidence" || f.Report != "" {
		t.Fatal("verification changed original evidence or failed to apply", f)
	}
	if _, err := d.SetFindingStatus(fid, FindingIgnored); err != nil {
		t.Fatal(err)
	}
	if err := d.FinishFindingCheck(id, "completed", ""); err != nil {
		t.Fatal(err)
	}
	f, _ = d.GetFinding(fid)
	if f.Status != FindingIgnored {
		t.Fatal("replay overwrote human disposition", f)
	}
}

func TestIndependentCheckStaleEvidenceAndManualDisposition(t *testing.T) {
	for _, modify := range []string{"evidence", "manual_triage"} {
		t.Run(modify, func(t *testing.T) {
			d, fid := independentCheckDB(t)
			check, conv, _, err := d.CreateFindingCheck(t.Context(), fid, FindingCheckKindVerify)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.StartFindingCheck(t.Context(), check.ID); err != nil {
				t.Fatal(err)
			}
			if err := d.RecordFindingCheckResult(t.Context(), conv.ID, "false_positive", "disproved", "actual negative control"); err != nil {
				t.Fatal(err)
			}
			if modify == "evidence" {
				_, err = d.Exec(`UPDATE findings SET evidence='new source evidence' WHERE id=$1`, fid)
			} else {
				_, err = d.SetFindingStatus(fid, FindingRiskAccepted)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := d.FinishFindingCheck(check.ID, "completed", ""); err != nil {
				t.Fatal(err)
			}
			f, _ := d.GetFinding(fid)
			full, _ := d.FindingCheckForConversation(t.Context(), conv.ID)
			if modify == "evidence" {
				if f.Status != FindingPending || f.VerificationStatus != VerificationUnverified || full.Applied || full.ApplyNote != "source_changed" {
					t.Fatal("stale check applied", f, full)
				}
			} else if f.Status != FindingRiskAccepted {
				t.Fatal("manual disposition was overwritten", f)
			}
		})
	}
}

func TestIndependentCheckFailureRestartAndDeletion(t *testing.T) {
	for _, terminal := range []string{"failed", "stopped", "completed"} {
		t.Run(terminal, func(t *testing.T) {
			d, fid := independentCheckDB(t)
			check, conv, _, err := d.CreateFindingCheck(t.Context(), fid, FindingCheckKindVerify)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.StartFindingCheck(t.Context(), check.ID); err != nil {
				t.Fatal(err)
			}
			if terminal != "completed" {
				if err := d.RecordFindingCheckResult(t.Context(), conv.ID, "verified", "summary", "proof"); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.FinishFindingCheck(check.ID, terminal, "fixture"); err != nil {
				t.Fatal(err)
			}
			full, _ := d.FindingCheckForConversation(t.Context(), conv.ID)
			f, _ := d.GetFinding(fid)
			if full.Status == "completed" || full.FinishedAt == nil || f.Status != FindingPending {
				t.Fatal("interrupted or conclusion-free run treated as verified", full, f)
			}
			next, conv2, created, err := d.CreateFindingCheck(t.Context(), fid, FindingCheckKindVerify)
			if err != nil || !created {
				t.Fatal(created, err)
			}
			if err := d.DeleteConversation(conv2.ID); err != nil {
				t.Fatal(err)
			}
			history, _ := d.ListFindingChecks(fid)
			if history[0].ID != next.ID || history[0].Status != "stopped" || history[0].ConversationID != nil {
				t.Fatal("deleting a conversation retained active occupancy", history)
			}
			last, _, _, err := d.CreateFindingCheck(t.Context(), fid, FindingCheckKindVerify)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.RecoverFindingChecks(); err != nil {
				t.Fatal(err)
			}
			history, _ = d.ListFindingChecks(fid)
			if history[0].ID != last.ID || history[0].Status != "stopped" {
				t.Fatal("restart did not seal check", history)
			}
		})
	}
	if d, fid := independentCheckDB(t); d != nil {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, _, err := d.CreateFindingCheck(ctx, fid, FindingCheckKindVerify); err == nil {
			t.Fatal("cancelled creation committed")
		}
	}
}

func TestIndependentFalsePositiveDismissesOnlySourceNodeAndInvalidatesGoal(t *testing.T) {
	d, fid := independentCheckDB(t)
	expID, err := d.CreateExploration("synthetic verification graph", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM explorations WHERE id=$1`, expID) })
	es := d.Exploration(expID)
	node, err := es.AddNode(KindFinding, map[string]any{"summary": "fixture"}, 5, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE findings SET node_id=$2 WHERE id=$1`, fid, node); err != nil {
		t.Fatal(err)
	}
	goal, err := es.AddGoal(map[string]any{"text": "fixture goal"}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if err := es.Link(node, RelProves, goal); err != nil {
		t.Fatal(err)
	}
	if err := es.SetNodeState(goal, "met"); err != nil {
		t.Fatal(err)
	}
	check, conv, _, err := d.CreateFindingCheck(t.Context(), fid, FindingCheckKindVerify)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.StartFindingCheck(t.Context(), check.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordFindingCheckResult(t.Context(), conv.ID, "false_positive", "disproved by control", "the synthetic marker was served for both valid and invalid inputs"); err != nil {
		t.Fatal(err)
	}
	if err := d.FinishFindingCheck(check.ID, "completed", ""); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := d.QueryRow(`SELECT state FROM exploration_nodes WHERE id=$1`, node).Scan(&state); err != nil || state != "dismissed" {
		t.Fatal("false-positive node stayed active", state, err)
	}
	if err := d.QueryRow(`SELECT state FROM exploration_nodes WHERE id=$1`, goal).Scan(&state); err != nil || state != "open" {
		t.Fatal("invalidated proof did not reopen its goal", state, err)
	}
}
