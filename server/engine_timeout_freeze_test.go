package server

import (
	"testing"
	"time"
)

func TestDetectFreeze(t *testing.T) {
	for _, test := range []struct {
		name                  string
		planned, actual, want time.Duration
	}{
		{"normal scheduling jitter", 30 * time.Second, 30500 * time.Millisecond, 0},
		{"suspension over threshold", 2 * time.Second, 67 * time.Second, 65 * time.Second},
		{"long host sleep", 30 * time.Second, 7*time.Hour + 30*time.Second, 7 * time.Hour},
		{"exact threshold", 30 * time.Second, 90 * time.Second, time.Minute},
		{"backward wall clock", 30 * time.Second, -time.Hour, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := detectFreeze(test.planned, test.actual); got != test.want {
				t.Fatalf("detectFreeze = %s, want %s", got, test.want)
			}
		})
	}
}

func TestFreezeCreditPersistsWithoutIncreasingConfiguredBudget(t *testing.T) {
	s, _, _ := trafficEvidenceServer(t)
	task, err := s.m.CreateTask("suspension credit test", "verify suspension time accounting", nil, 3600, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	original, err := s.m.StampTaskFirstRun(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(time.Second)
	if err := s.engine.shiftDeadlineAfterFreeze(task, since, 65*time.Second); err != nil {
		t.Fatal(err)
	}
	var deadline time.Time
	var budget int
	if err := s.m.pg.QueryRow(`SELECT deadline_at,timeout_seconds FROM tasks WHERE id=$1`, task.ID).Scan(&deadline, &budget); err != nil {
		t.Fatal(err)
	}
	if deadline.Unix() != original+65 || budget != 3600 || task.lifecycleSnapshot().DeadlineAt != original+65 {
		t.Fatalf("credit not persisted consistently: deadline=%d budget=%d live=%d", deadline.Unix(), budget, task.lifecycleSnapshot().DeadlineAt)
	}
	s.engine.deadline.Delete(task.ID) // reloading uses the persisted lifecycle value
	if got := s.engine.taskDeadline(task); got != deadline.Unix() {
		t.Fatalf("reloaded deadline=%d, want %d", got, deadline.Unix())
	}
	if err := s.m.ApplyTaskPause(task.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.engine.shiftDeadlineAfterFreeze(task, since, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := task.lifecycleSnapshot().DeadlineAt; got != deadline.Unix() {
		t.Fatalf("paused task was double-credited: %d, want %d", got, deadline.Unix())
	}
}
