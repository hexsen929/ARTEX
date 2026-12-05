package db

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/hexsen929/openai/notify"
)

func notificationLifecycleTask(t *testing.T, d *DB) *Task {
	t.Helper()
	task, err := d.CreateTaskWithOptions("private task body must stay local", "private goal must stay local", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM notification_events WHERE kind IN ('task_completed','goal_met') AND snapshot->>'task_id'=$1`, strconv.FormatInt(task.ID, 10))
		_ = d.DeleteTask(task.ID)
	})
	return task
}

func notificationLifecycleSnapshots(t *testing.T, d *DB, taskID int64, kind string) []notify.Snapshot {
	t.Helper()
	rows, err := d.Query(`SELECT snapshot FROM notification_events WHERE kind=$1 AND snapshot->>'task_id'=$2 ORDER BY id`, kind, strconv.FormatInt(taskID, 10))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []notify.Snapshot
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "private") {
			t.Fatalf("private task/goal body copied to outbox: %s", raw)
		}
		var snap notify.Snapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		out = append(out, snap)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNotificationTaskLifecycleEmitsOneFactPerTerminalRun(t *testing.T) {
	d := notifyTestDB(t)
	task := notificationLifecycleTask(t, d)
	if err := d.SetStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	if got := notificationLifecycleSnapshots(t, d, task.ID, notify.EventTaskCompleted); len(got) != 0 {
		t.Fatalf("nonterminal event: %+v", got)
	}
	if won, err := d.SetTerminalStatusGuarded(task.ID, "done", ""); err != nil || !won {
		t.Fatalf("finish won=%v: %v", won, err)
	}
	if won, err := d.SetTerminalStatusGuarded(task.ID, "timeout", ""); err != nil || won {
		t.Fatalf("late terminal won=%v: %v", won, err)
	}
	if err := d.SetStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetStatus(task.ID, "failed"); err != nil {
		t.Fatal(err)
	}
	got := notificationLifecycleSnapshots(t, d, task.ID, notify.EventTaskCompleted)
	if len(got) != 1 || got[0].TaskStatus != "done" || got[0].TaskID != task.ID {
		t.Fatalf("one immutable finish event expected: %+v", got)
	}
	if err := d.SetStatus(task.ID, "running"); err != nil {
		t.Fatal(err)
	}
	if won, err := d.SetTerminalStatusGuarded(task.ID, "timeout", ""); err != nil || !won {
		t.Fatalf("rerun won=%v: %v", won, err)
	}
	got = notificationLifecycleSnapshots(t, d, task.ID, notify.EventTaskCompleted)
	if len(got) != 2 || got[1].TaskStatus != "timeout" {
		t.Fatalf("rerun completion lost: %+v", got)
	}
}

func TestNotificationGoalLifecycleRequiresScopedProofAndDoesNotDuplicateMet(t *testing.T) {
	d := notifyTestDB(t)
	task := notificationLifecycleTask(t, d)
	es := d.Exploration(task.ExplorationID)
	goal, err := es.AddNode(KindGoal, map[string]any{"text": "private goal must stay local"}, 0, "open", "goals", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := es.SetNodeState(goal, "met"); err != nil {
		t.Fatal(err)
	}
	if got := notificationLifecycleSnapshots(t, d, task.ID, notify.EventGoalMet); len(got) != 0 {
		t.Fatalf("unproven goal notified: %+v", got)
	}
	if err := es.SetNodeState(goal, "open"); err != nil {
		t.Fatal(err)
	}
	proof, err := es.AddNode(KindFact, map[string]any{"summary": "private proof must stay local", "confidence": "observed", "source": "operator_input", "provenance": "operator"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := es.Link(proof, RelProves, goal); err != nil {
		t.Fatal(err)
	}
	if err := es.SetNodeState(goal, "met"); err != nil {
		t.Fatal(err)
	}
	if err := es.SetNodeState(goal, "met"); err != nil {
		t.Fatal(err)
	}
	got := notificationLifecycleSnapshots(t, d, task.ID, notify.EventGoalMet)
	if len(got) != 1 || got[0].GoalID != goal || len(got[0].EvidenceIDs) != 1 || got[0].EvidenceIDs[0] != proof {
		t.Fatalf("proof references/dedup lost: %+v", got)
	}
	if err := es.SetNodeState(goal, "open"); err != nil {
		t.Fatal(err)
	}
	if err := es.SetNodeState(goal, "met"); err != nil {
		t.Fatal(err)
	}
	if got := notificationLifecycleSnapshots(t, d, task.ID, notify.EventGoalMet); len(got) != 2 {
		t.Fatalf("goal reopening cycle lost: %+v", got)
	}
	if err := d.SetStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	completed := notificationLifecycleSnapshots(t, d, task.ID, notify.EventTaskCompleted)
	if len(completed) != 1 || completed[0].GoalsTotal != 1 || completed[0].GoalsMet != 1 {
		t.Fatalf("finish summary mismatch: %+v", completed)
	}
}

func TestNotificationLifecycleFailureDoesNotAbortTaskOrGoalWrite(t *testing.T) {
	d := notifyTestDB(t)
	task := notificationLifecycleTask(t, d)
	es := d.Exploration(task.ExplorationID)
	goal, err := es.AddNode(KindGoal, map[string]any{"text": "synthetic goal"}, 0, "open", "goals", nil)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := es.AddNode(KindFact, map[string]any{"summary": "synthetic proof"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := es.Link(proof, RelProves, goal); err != nil {
		t.Fatal(err)
	}
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() // rollback also removes this deliberately impossible constraint
	if _, err := tx.Exec(`ALTER TABLE notification_events ADD CONSTRAINT notify_lifecycle_never CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE tasks SET status='done', completed_at=now() WHERE id=$1`, task.ID); err != nil {
		t.Fatalf("notification fault blocked terminal write: %v", err)
	}
	if _, err := tx.Exec(`UPDATE exploration_nodes SET state='met',content_version=content_version+1 WHERE id=$1`, goal); err != nil {
		t.Fatalf("notification fault blocked goal write: %v", err)
	}
	var taskStatus, goalState string
	if err := tx.QueryRow(`SELECT status FROM tasks WHERE id=$1`, task.ID).Scan(&taskStatus); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(`SELECT state FROM exploration_nodes WHERE id=$1`, goal).Scan(&goalState); err != nil {
		t.Fatal(err)
	}
	if taskStatus != "done" || goalState != "met" {
		t.Fatalf("business write rolled back: task=%s goal=%s", taskStatus, goalState)
	}
}
