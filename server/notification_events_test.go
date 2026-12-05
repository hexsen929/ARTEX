package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/notify"
)

func TestLifecycleNotificationItemsAreBoundedReferences(t *testing.T) {
	for _, snap := range []notify.Snapshot{
		{Kind: notify.EventTaskCompleted, TaskID: 8, TaskStatus: "done", GoalsMet: 2, GoalsTotal: 3, FindingsTotal: 4},
		{Kind: notify.EventGoalMet, TaskID: 8, GoalID: 12, EvidenceIDs: []int64{22, 23}},
	} {
		// Even if a future producer adds model/body material to a snapshot, the
		// lifecycle renderer must not forward it to external push destinations.
		snap.Name = "secret-name-material"
		snap.Summary = "private-task-instructions-and-credentials"
		snap.VulnClass = "private-proof-body"
		it, err := lifecycleNotificationItem(snap, "https://example.test/")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{snap.Name, snap.Summary, snap.VulnClass} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("forwarded private lifecycle content: %s", raw)
			}
		}
		if it.DetailURL != "https://example.test/function/tasks/detail?id=8" || it.FindingID != 0 || it.TaskID != 8 {
			t.Fatalf("wrong lifecycle link: %+v", it)
		}
		if snap.Kind == notify.EventTaskCompleted && !strings.Contains(it.Summary, "2/3") {
			t.Fatal(it.Summary)
		}
	}
}

func TestLifecycleNotificationRejectsUnprovenOrNonterminalPayloads(t *testing.T) {
	for _, snap := range []notify.Snapshot{
		{Kind: notify.EventTaskCompleted, TaskStatus: "done"},
		{Kind: notify.EventTaskCompleted, TaskID: 1, TaskStatus: "running"},
		{Kind: notify.EventGoalMet, TaskID: 1, GoalID: 2},
		{Kind: notify.EventGoalMet, TaskID: 1, GoalID: 2, EvidenceIDs: []int64{0}},
		{Kind: notify.EventGoalMet, TaskID: 1, GoalID: 2, EvidenceIDs: make([]int64, 17)},
	} {
		if _, err := lifecycleNotificationItem(snap, ""); err == nil {
			t.Fatalf("accepted %+v", snap)
		}
	}
}

func TestNotificationLifecyclePersistsFansOutAndDeliversIndependently(t *testing.T) {
	f := newNotifyFixture(t)
	type destination struct {
		channelID int64
		hook      *fakeWebhook
		kind      string
	}
	var destinations []destination
	for _, tc := range []struct {
		kind   string
		filter map[string]any
	}{
		{notify.EventFindingCreated, map[string]any{}}, // existing channel defaults stay finding-only
		{notify.EventTaskCompleted, map[string]any{"on_finding_created": false, "on_task_completed": true}},
		{notify.EventGoalMet, map[string]any{"on_finding_created": false, "on_goal_met": true}},
	} {
		hook := newFakeWebhook(t)
		tc.filter["task_ids"] = []int64{f.taskID}
		id := f.createChannel(t, map[string]any{"name": tc.kind, "kind": notify.KindWebhook,
			"config": map[string]any{"url": hook.URL}, "filter": tc.filter})
		destinations = append(destinations, destination{id, hook, tc.kind})
	}
	f.record(t, "synthetic finding", "high")
	es := f.pg.Exploration(f.expID)
	goal, err := es.AddNode(db.KindGoal, map[string]any{"text": "private objective not for push"}, 0, "open", "goals", nil)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := es.AddNode(db.KindFact, map[string]any{"summary": "private proof payload"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := es.Link(proof, db.RelProves, goal); err != nil {
		t.Fatal(err)
	}
	if err := es.SetNodeState(goal, "met"); err != nil {
		t.Fatal(err)
	}
	if won, err := f.pg.SetTerminalStatusGuarded(f.taskID, "done", ""); err != nil || !won {
		t.Fatalf("finish won=%v err=%v", won, err)
	}
	for _, dst := range destinations {
		f.deliver(t, dst.channelID, "https://example.test")
		if dst.hook.count() != 1 {
			t.Fatalf("%s got %d pushes, want 1", dst.kind, dst.hook.count())
		}
		body := dst.hook.last(t)
		items, ok := body["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("invalid push: %v", body)
		}
		item, ok := items[0].(map[string]any)
		if !ok || item["event_kind"] != dst.kind {
			t.Fatalf("wrong event on %s: %v", dst.kind, body)
		}
		raw, _ := json.Marshal(body)
		if strings.Contains(string(raw), "private objective") || strings.Contains(string(raw), "private proof") {
			t.Fatalf("private lifecycle material leaked: %s", raw)
		}
		f.deliver(t, dst.channelID, "https://example.test")
		if dst.hook.count() != 1 {
			t.Fatalf("already delivered %s event sent twice", dst.kind)
		}
	}
}
