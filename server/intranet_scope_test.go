package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/stage"
)

func TestTaskTunnelBelongsToRejectsCrossTaskAndMissingRecords(t *testing.T) {
	owned := &db.TunnelRecord{TaskID: 7}
	for _, tc := range []struct {
		name   string
		record *db.TunnelRecord
		taskID int64
		want   bool
	}{
		{name: "owner", record: owned, taskID: 7, want: true},
		{name: "other task", record: owned, taskID: 8},
		{name: "missing record", taskID: 7},
		{name: "missing task", record: owned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskTunnelBelongsTo(tc.record, tc.taskID); got != tc.want {
				t.Fatalf("taskTunnelBelongsTo() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStageEntryMetadataDoesNotExposeBearerTokenOrURL(t *testing.T) {
	entry := stage.Entry{
		Token: "fixture-bearer-token", Name: "payload.bin", URL: "https://stage.invalid/s/fixture-bearer-token/payload.bin",
		TaskID: "7", Size: 12, ExpiresAt: time.Unix(1, 0), OneShot: true,
	}
	raw, err := json.Marshal(stageEntryMetadata(entry))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), entry.Token) || strings.Contains(string(raw), entry.URL) || strings.Contains(string(raw), "url") {
		t.Fatalf("stage metadata exposed a token or download URL: %s", raw)
	}
	if !strings.Contains(string(raw), entry.Name) || !strings.Contains(string(raw), entry.TaskID) {
		t.Fatalf("stage metadata omitted safe fields: %s", raw)
	}
}

func TestStageEntriesForTaskFiltersAndRedacts(t *testing.T) {
	entries := []stage.Entry{
		{Token: "task-7-secret", URL: "https://stage.invalid/s/task-7-secret/a.bin", Name: "a.bin", TaskID: "7"},
		{Token: "task-8-secret", URL: "https://stage.invalid/s/task-8-secret/b.bin", Name: "b.bin", TaskID: "8"},
		{Token: "global-secret", URL: "/s/global-secret/c.bin", Name: "c.bin"},
	}
	filtered := stageEntriesForTask(entries, 7)
	if len(filtered) != 1 || filtered[0]["name"] != "a.bin" {
		t.Fatalf("task-filtered stage entries = %#v", filtered)
	}
	all := stageEntriesForTask(entries, 0)
	if len(all) != 3 {
		t.Fatalf("unscoped stage entry count = %d, want all safe metadata", len(all))
	}
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"task-7-secret", "task-8-secret", "global-secret", "stage.invalid", "/s/"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("stage listing leaked %q: %s", secret, raw)
		}
	}
}

func TestSessionPublicAddressDropsReusablePathAndCredentials(t *testing.T) {
	got := sessionPublicAddress("https://user:password@host.invalid/shell.php?token=secret#fragment")
	if got != "https://host.invalid" {
		t.Fatalf("session display address = %q, want origin only", got)
	}
	if got := sessionPublicAddress("not a URL"); got != "" {
		t.Fatalf("invalid session display address = %q, want empty", got)
	}
}
