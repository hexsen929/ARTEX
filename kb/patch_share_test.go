package kb

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExplicitEditorialPatchPreservesUnmentionedAndSystemFields(t *testing.T) {
	base := Entry{ID: 7, Code: "fixture", Title: "human title", Category: "protocol", Content: "human body", Usage: "old usage", HitCount: 11, UsedOn: "private task", SourceFindingID: 9, SourceEvidenceVersion: 3, CreatedAt: "original", Manual: true}
	got, err := ApplyPatch(base, EntryPatch{"usage": json.RawMessage(`"new usage"`), "description": json.RawMessage(`"new description"`)})
	if err != nil || got.Usage != "new usage" || got.Description != "new description" || got.Title != base.Title || got.Content != base.Content || got.ID != base.ID || got.HitCount != base.HitCount || got.UsedOn != base.UsedOn || got.SourceFindingID != 9 || got.SourceEvidenceVersion != 3 || !got.Manual {
		t.Fatalf("patch lost existing data: %+v, %v", got, err)
	}
	for _, patch := range []EntryPatch{
		{}, {"hit_count": json.RawMessage(`0`)}, {"source_finding_id": json.RawMessage(`0`)},
		{"code": json.RawMessage(`"changed"`)}, {"asset_target": json.RawMessage(`"changed"`)},
		{"content": json.RawMessage(`null`)}, {"content": json.RawMessage(`12`)},
		{"verified": json.RawMessage(`true`)},
	} {
		if _, err := ApplyPatch(base, patch); err == nil {
			t.Fatalf("accepted unsupported editorial patch: %v", patch)
		}
	}
}

func TestSharedProjectionExcludesLocalContextAndRemainsImportable(t *testing.T) {
	e := Entry{ID: 7, Code: "fixture", Title: "reference", Category: "protocol", Kind: "poc", Content: "reusable body", Polarity: "positive", Verified: true, VerifiedNote: "private-evidence", Source: "task", SourceURL: "https://private.example.test/secret", SourceFindingID: 9, SourceEvidenceVersion: 3, OriginFindingID: 4, AssetTarget: "private-target", EngagementID: "private-id", EngagementName: "private-project", FoundByAgent: "private-agent", CreatedBy: "private-author", UsedOn: "private-use", HitCount: 11, Path: "/private/path", Filename: "private-file", CreatedAt: "private-created", UpdatedAt: "private-updated"}
	raw, err := json.Marshal(ShareProjection(e, true))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"private-", "private.example", "asset_target", "engagement_id", "engagement_name", "source_finding_id", "source_evidence_version", "origin_finding_id", "used_on", "hit_count", "found_by_agent", "created_by", "created_at", "updated_at", "filename", "\"id\"", "\"path\""} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("shared export leaked %q: %s", private, raw)
		}
	}
	var roundtrip Entry
	if err := json.Unmarshal(raw, &roundtrip); err != nil {
		t.Fatal(err)
	}
	if err := roundtrip.Validate(); err != nil || roundtrip.Content != e.Content || !roundtrip.Verified {
		t.Fatalf("shared projection is not importable: %+v, %v", roundtrip, err)
	}
	meta := ShareProjection(e, false)
	if meta.Content != "" || !meta.HasContent {
		t.Fatal("metadata-only share lost content availability or leaked body", meta)
	}
}
