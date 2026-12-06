package server

import (
	"testing"
	"time"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

func TestP0ClaimOverdue(t *testing.T) {
	now := time.Now()
	for _, test := range []struct {
		name        string
		priority    int
		topPriority int
		createdAt   time.Time
		want        bool
	}{
		{"highest priority waits past threshold", 10, 10, now.Add(-6 * time.Minute), true},
		{"threshold is inclusive", 8, 8, now.Add(-p0ClaimTimeout), true},
		{"lower priority is normal queueing", 8, 10, now.Add(-time.Hour), false},
		{"ordinary priority never alerts", 5, 5, now.Add(-time.Hour), false},
		{"recent high priority is not overdue", 10, 10, now.Add(-4 * time.Minute), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, waited := p0ClaimOverdue(test.priority, test.topPriority, test.createdAt, now)
			if got != test.want {
				t.Fatalf("overdue = %v, want %v", got, test.want)
			}
			if got && waited < p0ClaimTimeout {
				t.Fatalf("waited %v, below threshold %v", waited, p0ClaimTimeout)
			}
		})
	}
}

func TestP0ReportedCooldown(t *testing.T) {
	engine := NewEngine(nil)
	if !engine.p0MarkReported("task-a", 42) || engine.p0MarkReported("task-a", 42) {
		t.Fatal("an intent should be surfaced once per task")
	}
	if !engine.p0MarkReported("task-a", 43) || !engine.p0MarkReported("task-b", 42) {
		t.Fatal("cooldown should be scoped by task and intent")
	}
	engine.p0Unmark("task-a", 42)
	if !engine.p0MarkReported("task-a", 42) {
		t.Fatal("a failed hint write should permit retry")
	}
}

func TestP0ClaimWatchRecordsOneHintForHighestOpenPriority(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	task, err := s.m.CreateTask("priority watch test", "verify important queue entries are visible", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	engine := NewEngine(s.m)
	engine.SetAuthoritativeAgentResolver(func(*Task) (*agent.Planner, *agent.Worker) {
		return nil, agent.NewWorker(nil, "fixture", t.TempDir(), nil, 0, 0)
	})
	for _, priority := range []int{8, 10} {
		id, err := task.Store.AddIntent(map[string]any{"summary": "synthetic queued intent"}, priority, nil, "planner")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.m.pg.Exec(`UPDATE exploration_nodes SET created_at=now()-interval '6 minutes' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	engine.reportOverdueP0Intents(task)
	engine.reportOverdueP0Intents(task)
	hints, err := task.Store.ListByKind(db.KindHint, 20)
	if err != nil || len(hints) != 1 {
		t.Fatalf("watch should record one hint for the highest-priority intent, got %d: %v", len(hints), err)
	}
	if hints[0].Origin != "scheduler" || hints[0].State != "active" {
		t.Fatalf("unexpected scheduler hint: %+v", hints[0])
	}
}
