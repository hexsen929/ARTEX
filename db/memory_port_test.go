package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryNativePortRoleRevocationAndExpiry(t *testing.T) {
	d := memoryFixtureDB(t)
	task := memoryFixtureTask(t, d)
	entry, err := d.CreateManualMemory(t.Context(), MemoryInput{Title: "role fixture", Content: "synthetic compatibility method", Kind: "procedure", OriginTaskID: task.ID, AllowedRoles: []string{"worker"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		role  string
		count int
	}{{"worker", 1}, {"planner", 0}} {
		entries, _, err := d.SearchMemory(t.Context(), MemorySearchInput{TaskID: task.ID, AgentKey: tc.role, Query: "compatibility"})
		if err != nil || len(entries) != tc.count {
			t.Fatal(tc, entries, err)
		}
	}
	settings, err := d.GetMemorySettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	admission := MemoryAdmission{TaskID: task.ID, AgentKey: "worker", SettingsEpoch: settings.Epoch, References: []MemoryRef{{ID: entry.ID, Version: entry.Version}}}
	if err = d.ValidateMemoryAdmission(t.Context(), admission); err != nil {
		t.Fatal(err)
	}
	in := MemoryInput{Title: entry.Title, Content: entry.Content, Kind: entry.Kind, State: "active", OriginTaskID: task.ID, AllowedRoles: []string{"planner"}}
	entry, err = d.EditMemoryEntry(t.Context(), entry.ID, in, entry.Version)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.ValidateMemoryAdmission(t.Context(), admission); !errors.Is(err, ErrMemoryStale) {
		t.Fatal("role revocation ignored", err)
	}
	expired := time.Now().Add(-time.Second)
	in.ExpiresAt = &expired
	if _, err = d.EditMemoryEntry(t.Context(), entry.ID, in, entry.Version); err != nil {
		t.Fatal(err)
	}
	entries, _, err := d.SearchMemory(context.Background(), MemorySearchInput{TaskID: task.ID, AgentKey: "planner", Query: "compatibility"})
	if err != nil || len(entries) != 0 {
		t.Fatal("expired memory recalled", entries, err)
	}
}
