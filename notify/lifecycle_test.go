package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestLifecycleNotificationFiltersAreIndependentAndScoped(t *testing.T) {
	off := false
	for _, tc := range []struct {
		name   string
		filter Filter
		event  Snapshot
		want   bool
	}{
		{"existing finding default", Filter{}, Snapshot{Kind: EventFindingCreated}, true},
		{"new findings disabled", Filter{OnFindingCreated: &off}, Snapshot{Kind: EventFindingCreated}, false},
		{"task opt in", Filter{}, Snapshot{Kind: EventTaskCompleted}, false},
		{"goal opt in", Filter{}, Snapshot{Kind: EventGoalMet}, false},
		{"login opt in", Filter{}, Snapshot{Kind: EventLogin}, false},
		{"login enabled", Filter{OnLogin: true}, Snapshot{Kind: EventLogin}, true},
		{"login ignores severity", Filter{OnLogin: true, MinSeverity: "critical"}, Snapshot{Kind: EventLogin}, true},
		{"task independent", Filter{OnFindingCreated: &off, OnTaskCompleted: true}, Snapshot{Kind: EventTaskCompleted}, true},
		{"goal independent", Filter{OnTaskCompleted: true}, Snapshot{Kind: EventGoalMet}, false},
		{"goal not severity", Filter{OnGoalMet: true, MinSeverity: "critical", VulnClassInclude: []string{"sqli"}}, Snapshot{Kind: EventGoalMet}, true},
		{"task scope excluded", Filter{OnTaskCompleted: true, TaskIDs: []int64{4}}, Snapshot{Kind: EventTaskCompleted, TaskID: 9}, false},
		{"task scope included", Filter{OnTaskCompleted: true, TaskIDs: []int64{4}}, Snapshot{Kind: EventTaskCompleted, TaskID: 4}, true},
		{"asset scope fails closed", Filter{OnGoalMet: true, AssetIDs: []int64{3}}, Snapshot{Kind: EventGoalMet}, false},
		{"status still independent", Filter{OnFindingCreated: &off, OnStatusChange: true}, Snapshot{Kind: EventFindingStatusChanged}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Match(tc.filter, tc.event); got != tc.want {
				t.Fatalf("Match = %v, want %v", got, tc.want)
			}
		})
	}
	// Explicit false survives read/write; it must not turn back into the legacy
	// default true when a channel is edited or fanned out by another process.
	f := ParseFilter([]byte(`{"on_finding_created":false,"on_task_completed":true,"on_goal_met":true}`))
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	f = ParseFilter(raw)
	if f.OnFindingCreated == nil || *f.OnFindingCreated || !f.OnTaskCompleted || !f.OnGoalMet {
		t.Fatalf("event switches did not round-trip: %s", raw)
	}
}

func TestLifecycleNotificationsRenderAcrossExistingAdapters(t *testing.T) {
	m := Message{Items: []Item{{Kind: EventGoalMet, TaskID: 7, GoalID: 11,
		Name: "Task #7: goal #11 achieved", Summary: "Recorded proof nodes: #21.", EvidenceIDs: []int64{21},
		DetailURL: "https://example.test/function/tasks/detail?id=7"}}}
	markdown, kept := markdownBody(m, 4096)
	if kept != 1 {
		t.Fatalf("markdown kept=%d", kept)
	}
	telegram, kept := telegramHTML(m)
	if kept != 1 {
		t.Fatalf("telegram kept=%d", kept)
	}
	card, kept := feishuCard(m)
	if kept != 1 {
		t.Fatalf("feishu kept=%d", kept)
	}
	rawCard, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"DingTalk/WeCom": markdown, "Telegram": telegram,
		"Feishu": string(rawCard), "Email": htmlBody(m, 0),
	} {
		if !strings.Contains(body, "Goal achieved") || !strings.Contains(body, "Recorded proof nodes") || !strings.Contains(body, "id=7") {
			t.Errorf("%s lifecycle content missing: %s", name, body)
		}
	}
	body, err := renderWebhookBody("", m)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Items []struct {
			Kind        string  `json:"event_kind"`
			TaskID      int64   `json:"task_id"`
			GoalID      int64   `json:"goal_id"`
			EvidenceIDs []int64 `json:"evidence_ids"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Items) != 1 || payload.Items[0].Kind != EventGoalMet || payload.Items[0].TaskID != 7 || payload.Items[0].GoalID != 11 || len(payload.Items[0].EvidenceIDs) != 1 {
		t.Fatalf("webhook lost lifecycle references: %s", body)
	}
}

func TestMixedLifecycleDigestUsesNotificationWordingAndWholeItems(t *testing.T) {
	m := Message{Batch: true, WindowMinutes: 30}
	for i := 0; i < 50; i++ {
		m.Items = append(m.Items, Item{Kind: EventTaskCompleted, TaskID: int64(i + 1), Name: fmt.Sprintf("Task #%d finished", i+1), Summary: strings.Repeat("summary ", 20)})
	}
	m.Items = append(m.Items, Item{Kind: EventFindingCreated, Name: "finding", Severity: "high"})
	if title := markdownTitle(m); !strings.Contains(title, "Notification digest") {
		t.Fatal(title)
	}
	if title := telegramBatchTitle(m, m.Items, len(m.Items)); !strings.Contains(title, "Notification digest") {
		t.Fatal(title)
	}
	if intro := htmlBatchIntro(m); !strings.Contains(intro, "notifications") {
		t.Fatal(intro)
	}
	body, kept := markdownBody(m, 4096)
	if kept <= 0 || kept >= len(m.Items) || !strings.Contains(body, "notifications") || !strings.Contains(body, "next message") {
		t.Fatalf("mixed digest packing/wording: kept=%d body=%s", kept, body)
	}
}
