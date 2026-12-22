package db

import "testing"

func TestStrategyLadderCountsOnlyConsecutiveVerifiedNegativeIntents(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTask("strategy ladder fixture", "negative outcomes reset on interruption or inconclusive evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()
	store := d.Exploration(task.ExplorationID)
	for i := 0; i < 3; i++ {
		intent, err := store.AddIntent(map[string]any{"summary": "tested direction"}, 5, nil, "planner")
		if err != nil {
			t.Fatal(err)
		}
		fact, err := store.AddNode(KindFact, map[string]any{"summary": "verified negative response", "evidence": "HTTP 404 proved route absent for tested method", "source": "target_response", "provenance": "recorded_activity", "confidence": "observed", "outcome": "negative"}, 5, "confirmed", "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Link(intent, RelYields, fact); err != nil {
			t.Fatal(err)
		}
		if err := store.SetNodeState(intent, "done"); err != nil {
			t.Fatal(err)
		}
	}
	ladder, err := store.StrategyLadder()
	if err != nil {
		t.Fatal(err)
	}
	if ladder.NegativeStreak != 3 || !ladder.BreadthRequired || ladder.DepthPriorityCap != 2 || ladder.BreadthActive {
		t.Fatalf("ladder=%+v", ladder)
	}
	intent, err := store.AddIntent(map[string]any{"summary": "network failed"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	fact, err := store.AddNode(KindFact, map[string]any{"summary": "timeout", "evidence": "the recorded tool timed out without a target response", "source": "inference", "provenance": "unverified", "confidence": "inferred", "outcome": "inconclusive"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Link(intent, RelYields, fact); err != nil {
		t.Fatal(err)
	}
	if err := store.SetNodeState(intent, "done"); err != nil {
		t.Fatal(err)
	}
	ladder, err = store.StrategyLadder()
	if err != nil {
		t.Fatal(err)
	}
	if ladder.NegativeStreak != 0 || ladder.BreadthRequired {
		t.Fatalf("inconclusive response advanced negative streak: %+v", ladder)
	}
}
