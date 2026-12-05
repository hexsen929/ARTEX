package db

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/hexsen929/openai/kb"
)

func TestKBExplicitUpdatePreservesHumanFieldsAndRejectsStaleToken(t *testing.T) {
	d, code := pocPortDB(t)
	ctx := context.Background()
	entry := kb.Entry{Code: code, Title: "human title", Category: "protocol", Content: "human body", Manual: true, CreatedBy: "human", EngagementName: "private fixture"}
	inserted, _, err := d.KBPut(ctx, entry)
	if err != nil {
		t.Fatal(err)
	}
	preserved, created, err := d.KBInsertIfAbsent(ctx, kb.Entry{Code: code, Title: "incoming title", Category: "protocol", Content: "incoming body"})
	if err != nil || created || preserved.ID != inserted.ID || preserved.Title != entry.Title || preserved.Content != entry.Content {
		t.Fatal("insert-if-absent misreported or replaced the existing row", preserved, created, err)
	}
	current, err := d.KBGet(ctx, code, true, "synthetic reuse")
	if err != nil {
		t.Fatal(err)
	}
	patch := kb.EntryPatch{"usage": json.RawMessage(`"explicit new usage"`)}
	updated, err := d.KBUpdate(ctx, code, current.UpdatedAt, patch)
	if err != nil || updated.ID != inserted.ID || updated.Usage != "explicit new usage" || updated.Content != entry.Content || updated.Title != entry.Title || updated.HitCount != 1 || updated.UsedOn != "synthetic reuse" || updated.CreatedBy != "human" || updated.EngagementName != entry.EngagementName || updated.UpdatedAt == current.UpdatedAt {
		t.Fatal("explicit merge changed unrequested data", updated, err)
	}
	if _, err = d.KBUpdate(ctx, code, current.UpdatedAt, kb.EntryPatch{"content": json.RawMessage(`"stale overwrite"`)}); !errors.Is(err, ErrKBEditConflict) {
		t.Fatal("accepted stale editorial update", err)
	}
	got, err := d.KBGet(ctx, code, false, "")
	if err != nil || got.Content != entry.Content || got.Usage != updated.Usage || got.HitCount != 1 || got.CreatedAt != current.CreatedAt {
		t.Fatal(got, err)
	}
}

func TestKBExplicitUpdateRetainsLiveFindingEvidenceFence(t *testing.T) {
	d, code := pocPortDB(t)
	ctx := context.Background()
	finding, err := d.AddFinding(0, 0, "protocol", "fixture source", "low", "fixture summary", "fixture evidence", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM findings WHERE id=$1`, finding) })
	if _, err = d.Exec(`UPDATE findings SET verification_status='verified',status='confirmed',evidence_version=3 WHERE id=$1`, finding); err != nil {
		t.Fatal(err)
	}
	entry := kb.Entry{Code: code, Title: "linked fixture", Category: "protocol", Content: "fixture", Verified: true, VerifiedNote: "synthetic evidence", SourceFindingID: finding, SourceEvidenceVersion: 3}
	if _, _, err = d.KBPut(ctx, entry); err != nil {
		t.Fatal(err)
	}
	current, err := d.KBGet(ctx, code, false, "")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := d.KBUpdate(ctx, code, current.UpdatedAt, kb.EntryPatch{"usage": json.RawMessage(`"curated usage"`)})
	if err != nil || updated.SourceFindingID != finding || updated.SourceEvidenceVersion != 3 {
		t.Fatal(updated, err)
	}
	if _, err = d.Exec(`UPDATE findings SET evidence_version=4 WHERE id=$1`, finding); err != nil {
		t.Fatal(err)
	}
	if _, err = d.KBUpdate(ctx, code, updated.UpdatedAt, kb.EntryPatch{"usage": json.RawMessage(`"stale source"`)}); !errors.Is(err, ErrKBSourceStale) {
		t.Fatal("editorial merge bypassed finding evidence version", err)
	}
}
