package db

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// This is the deployed pre-0036 shape, not a current table with columns dropped.
// Existing ledger entries through 0039 must stay immutable during the repair.
const legacyFindingChecksDDL = `CREATE TABLE finding_checks (
 id BIGSERIAL PRIMARY KEY,
 finding_id BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('verify','retest')),
 conversation_id BIGINT UNIQUE REFERENCES conversations(id) ON DELETE SET NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','running','completed','failed','stopped')),
 verdict TEXT NOT NULL DEFAULT '' CHECK(verdict IN ('','verified','false_positive','inconclusive')),
 snapshot JSONB NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 evidence TEXT NOT NULL DEFAULT '',
 error TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 started_at TIMESTAMPTZ,
 finished_at TIMESTAMPTZ
);`

func findingCheckMigrationPrefix(t *testing.T, before string) fstest.MapFS {
	t.Helper()
	out := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationsFS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= before {
			continue
		}
		data, err := fs.ReadFile(migrationsFS(), entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = &fstest.MapFile{Data: data}
	}
	return out
}

func findingChecksRowsJSON(t *testing.T, d *DB, legacyColumns bool) string {
	t.Helper()
	expr := "to_jsonb(c)"
	if legacyColumns {
		expr += "-'source_fingerprint'-'applied'-'apply_note'"
	}
	var out string
	if err := d.QueryRow(`SELECT COALESCE(jsonb_agg(` + expr + ` ORDER BY id),'[]'::jsonb)::text FROM finding_checks c`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLegacyFindingChecksMigrationPreservesHistoryAndRestoresAPI(t *testing.T) {
	dsn := scratchDSN(t, "legacy_finding_checks")
	d, err := openWithMigrations(dsn, findingCheckMigrationPrefix(t, "0036_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if d != nil {
			d.Close()
		}
	})
	if _, err := d.Exec(legacyFindingChecksDDL); err != nil {
		t.Fatal(err)
	}
	var runningID, runningFindingID, reusableFindingID int64
	for _, status := range []string{"pending", "running", "completed", "failed", "stopped"} {
		fid, err := d.AddFinding(0, 0, "legacy-check", status, "high", "original summary", "original evidence", "worker", nil)
		if err != nil {
			t.Fatal(err)
		}
		var conversationID, checkID int64
		if err := d.QueryRow(`INSERT INTO conversations(agent_key,title) VALUES('pentest',$1) RETURNING id`, "legacy "+status).Scan(&conversationID); err != nil {
			t.Fatal(err)
		}
		snapshot := fmt.Sprintf(`{"finding":{"id":%d,"status":"pending","evidence":"old immutable evidence"},"legacy_extra":{"keep":true}}`, fid)
		if err := d.QueryRow(`INSERT INTO finding_checks(finding_id,kind,conversation_id,status,verdict,snapshot,summary,evidence,error,created_at,started_at,finished_at)
 VALUES($1,'verify',$2,$3,'verified',$4,'saved conclusion','saved proof','historical note','2026-11-01 01:02:03Z',
 CASE WHEN $3='pending' THEN NULL ELSE '2026-11-01 01:03:03Z'::timestamptz END,
 CASE WHEN $3 IN ('pending','running') THEN NULL ELSE '2026-11-01 01:04:03Z'::timestamptz END) RETURNING id`, fid, conversationID, status, snapshot).Scan(&checkID); err != nil {
			t.Fatal(err)
		}
		if status == "running" {
			runningID, runningFindingID = checkID, fid
		}
		if status == "stopped" {
			reusableFindingID = fid
		}
	}
	wantLegacy := findingChecksRowsJSON(t, d, false)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	// Reproduce the actual failure: migrations 0036..0039 are recorded, but
	// CREATE IF NOT EXISTS left the legacy columns untouched.
	d, err = openWithMigrations(dsn, findingCheckMigrationPrefix(t, "0040_"))
	if err != nil {
		t.Fatal(err)
	}
	before := readApplied(t, d)
	if _, err := d.ListFindingChecks(runningFindingID); err == nil || !strings.Contains(err.Error(), "applied") {
		t.Fatalf("legacy fixture did not reproduce the missing applied column: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if got := findingChecksRowsJSON(t, d, true); got != wantLegacy {
		t.Fatalf("migration changed legacy history:\nbefore %s\nafter  %s", wantLegacy, got)
	}
	after := readApplied(t, d)
	if len(after) <= len(before) || after[len(before)].version != 40 {
		t.Fatalf("expected forward migrations beginning with 0040: before=%+v after=%+v", before, after)
	}
	assertEmbeddedApplied(t, d)
	for i := range before {
		if before[i].version != after[i].version || before[i].name != after[i].name || before[i].checksum != after[i].checksum || !before[i].appliedAt.Equal(after[i].appliedAt) {
			t.Fatalf("historical migration ledger changed: before=%+v after=%+v", before[i], after[i])
		}
	}
	var unknown, indexes, constrained int
	if err := d.QueryRow(`SELECT count(*) FROM finding_checks WHERE source_fingerprint='' AND NOT applied AND apply_note=''`).Scan(&unknown); err != nil || unknown != 5 {
		t.Fatalf("unknown legacy seals must remain unapplied: count=%d err=%v", unknown, err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM pg_indexes WHERE schemaname=current_schema() AND tablename='finding_checks' AND indexname IN ('idx_finding_checks_history','idx_finding_checks_active')`).Scan(&indexes); err != nil || indexes != 2 {
		t.Fatalf("verification indexes missing: count=%d err=%v", indexes, err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='finding_checks'
 AND column_name IN ('source_fingerprint','applied','apply_note') AND is_nullable='NO' AND column_default IS NOT NULL`).Scan(&constrained); err != nil || constrained != 3 {
		t.Fatalf("new legacy columns lack non-null defaults: count=%d err=%v", constrained, err)
	}
	history, err := d.ListFindingChecks(runningFindingID)
	if err != nil || len(history) != 1 || history[0].Status != "running" || history[0].Applied {
		t.Fatalf("history API unavailable or lifecycle changed: %+v %v", history, err)
	}
	// Never manufacture a revision seal for old active work and accidentally
	// apply its staged conclusion against the current finding.
	if err := d.FinishFindingCheck(runningID, "completed", ""); err != nil {
		t.Fatal(err)
	}
	history, err = d.ListFindingChecks(runningFindingID)
	if err != nil || len(history) != 1 || history[0].Applied || history[0].ApplyNote != "source_changed" {
		t.Fatalf("unsealed legacy result was applied: %+v %v", history, err)
	}
	finding, err := d.GetFinding(runningFindingID)
	if err != nil || finding.Status != FindingPending || finding.VerificationStatus != VerificationUnverified {
		t.Fatalf("unsealed legacy result changed source finding: %+v %v", finding, err)
	}
	check, conv, created, err := d.CreateFindingCheck(t.Context(), reusableFindingID, FindingCheckKindVerify)
	if err != nil || !created || check == nil || conv == nil {
		t.Fatalf("new verification failed after legacy upgrade: %+v %+v %v %v", check, conv, created, err)
	}
	if started, err := d.StartFindingCheck(t.Context(), check.ID); err != nil || !started {
		t.Fatalf("new check failed to start: %v %v", started, err)
	}
	if err := d.RecordFindingCheckResult(t.Context(), conv.ID, "verified", "new conclusion", "new independent proof"); err != nil {
		t.Fatal(err)
	}
	if err := d.FinishFindingCheck(check.ID, "completed", ""); err != nil {
		t.Fatal(err)
	}
	history, err = d.ListFindingChecks(reusableFindingID)
	if err != nil || len(history) != 2 || history[0].ID != check.ID || !history[0].Applied {
		t.Fatalf("new sealed verification failed to apply: %+v %v", history, err)
	}
	wantCurrent := findingChecksRowsJSON(t, d, false)
	compatibilitySQL, err := fs.ReadFile(migrationsFS(), "0040_legacy_finding_checks.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := d.Exec(string(compatibilitySQL)); err != nil {
			t.Fatalf("compatibility SQL is not independently idempotent: %v", err)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if got := findingChecksRowsJSON(t, d, false); got != wantCurrent {
		t.Fatalf("reopen rewrote verification history:\nbefore %s\nafter  %s", wantCurrent, got)
	}
}

func TestLegacyFindingChecksMigrationPreservesModernSeals(t *testing.T) {
	dsn := scratchDSN(t, "modern_finding_checks")
	d, err := openWithMigrations(dsn, findingCheckMigrationPrefix(t, "0040_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if d != nil {
			d.Close()
		}
	})
	fid, err := d.AddFinding(0, 0, "modern-check", "sealed verification", "high", "summary", "evidence", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO finding_checks(finding_id,kind,status,verdict,snapshot,source_fingerprint,applied,apply_note)
 VALUES($1,'verify','completed','verified','{"immutable":true}','existing_revision_seal',true,'keep exact note')`, fid); err != nil {
		t.Fatal(err)
	}
	want := findingChecksRowsJSON(t, d, false)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if got := findingChecksRowsJSON(t, d, false); got != want {
		t.Fatalf("compatibility migration rewrote a modern sealed check:\nbefore %s\nafter  %s", want, got)
	}
}
