package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/kb"
)

func pocPortDB(t *testing.T) (*DB, string) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("pocport%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM kb_entries WHERE code LIKE $1`, prefix+"%"); d.Close() })
	return d, prefix
}
func TestPOCLibraryPortCRUDReuseAndFilters(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	entry := kb.Entry{Code: prefix, Title: prefix + " alpha", Category: "protocol", Kind: "poc", Content: "synthetic reference", Polarity: "context"}
	saved, created, err := d.KBPut(ctx, entry)
	if err != nil || !created || saved.ID == 0 {
		t.Fatal(saved, created, err)
	}
	entry.Title += " edited"
	if _, created, err = d.KBPut(ctx, entry); err != nil || created {
		t.Fatal("edit", created, err)
	}
	if _, _, err = d.KBInsertIfAbsent(ctx, kb.Entry{Code: prefix, Title: "must not overwrite", Category: "protocol"}); err != nil {
		t.Fatal(err)
	}
	got, err := d.KBGet(ctx, prefix, false, "")
	if err != nil || got.Title != entry.Title || got.HitCount != 0 {
		t.Fatal(got, err)
	}
	got, err = d.KBGet(ctx, fmt.Sprint(saved.ID), true, "synthetic task")
	if err != nil || got.Code != prefix || got.HitCount != 1 {
		t.Fatal("reuse", got, err)
	}
	no := false
	yes := true
	rows, err := d.KBSearchEntries(ctx, kb.Query{Q: prefix, Verified: &no, Polarity: "context"})
	if err != nil || len(rows) != 1 || rows[0].Content != "" {
		t.Fatal(rows, err)
	}
	rows, err = d.KBSearchEntries(ctx, kb.Query{Q: prefix, Verified: &yes})
	if err != nil || len(rows) != 0 {
		t.Fatal("verification filter", rows, err)
	}
}
func TestPOCLibraryPortEvidenceWithdrawalAndCapture(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	id, err := d.AddFinding(0, 0, "protocol", prefix, "low", "fixture summary", "fixture evidence", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`DELETE FROM kb_entries WHERE source_finding_id=$1`, id)
		_, _ = d.Exec(`DELETE FROM findings WHERE id=$1`, id)
	})
	if _, err = d.Exec(`UPDATE findings SET verification_status='verified',status='confirmed',evidence_version=3 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	entry := kb.Entry{Code: prefix, Title: prefix, Category: "protocol", Content: "fixture evidence", Verified: true, VerifiedNote: "fixture verification", SourceFindingID: id, SourceEvidenceVersion: 3}
	if _, _, err = d.KBPut(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if _, err = d.KBGet(ctx, prefix, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`UPDATE findings SET evidence_version=4 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err = d.KBGet(ctx, prefix, true, "must not count"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("stale reference returned", err)
	}
	if _, _, err = d.KBPut(ctx, entry); !errors.Is(err, ErrKBSourceStale) {
		t.Fatal("stale write accepted", err)
	}
	var hits int
	if err = d.QueryRow(`SELECT hit_count FROM kb_entries WHERE code=$1`, prefix).Scan(&hits); err != nil || hits != 0 {
		t.Fatal(hits, err)
	}
	if _, err = d.CaptureVerifiedPOCs(ctx, 0, time.Now().Add(-time.Minute), 100); err != nil {
		t.Fatal(err)
	}
	code := fmt.Sprintf("finding-%d-v4", id)
	captured, err := d.KBGet(ctx, code, false, "")
	if err != nil || captured.SourceEvidenceVersion != 4 {
		t.Fatal(captured, err)
	}
	captured.Title = "manual edit retained"
	if _, _, err = d.KBPut(ctx, captured); err != nil {
		t.Fatal(err)
	}
	if _, err = d.CaptureVerifiedPOCs(ctx, 0, time.Now().Add(-time.Minute), 100); err != nil {
		t.Fatal(err)
	}
	captured, err = d.KBGet(ctx, code, false, "")
	if err != nil || captured.Title != "manual edit retained" {
		t.Fatal(captured, err)
	}
	if _, err = d.Exec(`UPDATE findings SET verification_status='unverified' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err = d.KBGet(ctx, code, false, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("withdrawn verdict still usable", err)
	}
}
func TestPOCLibraryPortJSONImportAtomicAndDetached(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	input := []kb.Entry{{Code: prefix, Title: "fixture", Category: "protocol", Content: "fixture", SourceFindingID: 987654, SourceEvidenceVersion: 12}}
	n, err := d.KBImportEntries(ctx, input)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	entry, err := d.KBGet(ctx, prefix, false, "")
	if err != nil || entry.SourceFindingID != 0 || entry.OriginFindingID != 987654 {
		t.Fatal("cross-database relation retained", entry, err)
	}
	input[0].Title = "must not replace"
	if n, err = d.KBImportEntries(ctx, input); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	input = []kb.Entry{{Code: prefix + "-rollback", Title: "valid", Category: "protocol"}, {Code: prefix + "-invalid", Title: "invalid", Category: "not-a-category"}}
	if _, err = d.KBImportEntries(ctx, input); err == nil {
		t.Fatal("invalid import accepted")
	}
	if _, err = d.KBGet(ctx, prefix+"-rollback", false, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("partial import committed", err)
	}
}
func TestPOCLibraryPortLegacySQLiteReadOnlyAndIdempotent(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "knowledge.db")
	legacy, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields("code title kind category cve component versions severity language source source_url description usage content path verified verified_note hit_count used_on engagement_id engagement_name asset_target found_by_agent tags created_by created_at updated_at")
	columns := []string{}
	for _, field := range fields {
		columns = append(columns, field+" TEXT")
	}
	if _, err = legacy.Exec(`CREATE TABLE poc (` + strings.Join(columns, ",") + `)`); err != nil {
		t.Fatal(err)
	}
	values := make([]any, len(fields))
	for i := range values {
		values[i] = ""
	}
	values[0] = prefix
	values[1] = "legacy fixture"
	values[2] = "poc"
	values[3] = "protocol"
	values[13] = "fixture body"
	values[15] = "1"
	values[16] = "original fixture evidence"
	values[17] = "9"
	if _, err = legacy.Exec(`INSERT INTO poc VALUES (`+strings.TrimSuffix(strings.Repeat("?,", len(fields)), ",")+`)`, values...); err != nil {
		t.Fatal(err)
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := d.ImportLegacyKB(ctx, dir); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := d.ImportLegacyKB(ctx, dir); err != nil || n != 0 {
		t.Fatal("non-idempotent import", n, err)
	}
	after, err := os.ReadFile(file)
	if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
		t.Fatal("legacy database changed", err)
	}
	entry, err := d.KBGet(ctx, prefix, false, "")
	if err != nil || entry.HitCount != 9 || !entry.Verified {
		t.Fatal(entry, err)
	}
	raw, _ := json.Marshal(entry)
	if !strings.Contains(string(raw), "fixture body") {
		t.Fatal("body missing")
	}
}
