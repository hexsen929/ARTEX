package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hexsen929/openai/kb"
)

var ErrKBSourceStale = errors.New("POC source finding is unavailable or its evidence has changed")

// Imported verification labels are reference claims. A live linked finding must
// additionally retain its verdict and exact evidence version at retrieval time.
const kbCurrentSourceSQL = `(source_finding_id IS NULL OR EXISTS (
 SELECT 1 FROM findings f WHERE f.id=kb_entries.source_finding_id
 AND f.status NOT IN ('ignored','duplicate')
 AND (body->>'verified' IS DISTINCT FROM 'true' OR (
   ((f.verification_status='verified' AND f.status<>'false_positive')
    OR (polarity='negative' AND f.verification_status='false_positive'))
   AND f.evidence_version=COALESCE((body->>'source_evidence_version')::bigint,-1)
 ))))`

func kbFindingID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

func (d *DB) kbWrite(ctx context.Context, e kb.Entry, replace bool) (kb.Entry, bool, error) {
	if err := e.Validate(); err != nil {
		return e, false, err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return e, false, err
	}
	defer tx.Rollback()
	if e.SourceFindingID != 0 {
		var verification, status string
		var version int64
		err = tx.QueryRowContext(ctx, `SELECT verification_status,status,evidence_version FROM findings WHERE id=$1 FOR SHARE`, e.SourceFindingID).Scan(&verification, &status, &version)
		if err == sql.ErrNoRows {
			return e, false, ErrKBSourceStale
		}
		if err != nil {
			return e, false, err
		}
		valid := verification == "verified" && status != "false_positive" || e.Polarity == "negative" && verification == "false_positive"
		if status == "ignored" || status == "duplicate" || e.Verified && (!valid || e.SourceEvidenceVersion != version) {
			return e, false, ErrKBSourceStale
		}
	}
	body, err := json.Marshal(e)
	if err != nil {
		return e, false, err
	}
	conflict := `DO NOTHING`
	if replace {
		conflict = `DO UPDATE SET body=EXCLUDED.body,polarity=EXCLUDED.polarity,source_finding_id=EXCLUDED.source_finding_id,updated_at=now()`
	}
	var created bool
	err = tx.QueryRowContext(ctx, `INSERT INTO kb_entries(code,body,polarity,source_finding_id) VALUES($1,$2::jsonb,$3,$4) ON CONFLICT(code) `+conflict+` RETURNING id,(xmax=0)`, e.Code, body, e.Polarity, kbFindingID(e.SourceFindingID)).Scan(&e.ID, &created)
	if err == sql.ErrNoRows {
		// A preserved entry must be reported with its actual identity/content,
		// not with the incoming unsaved object and an id of zero.
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return e, false, rollbackErr
		}
		existing, lookupErr := d.KBGet(ctx, e.Code, false, "")
		return existing, false, lookupErr
	}
	if err != nil {
		return e, false, err
	}
	if err = tx.Commit(); err != nil {
		return e, false, err
	}
	return e, created, nil
}

func (d *DB) KBConfig(ctx context.Context) (kb.Config, error) {
	var c kb.Config
	var raw []byte
	err := d.QueryRowContext(ctx, `SELECT body FROM poc_library_config WHERE singleton`).Scan(&raw)
	if err == sql.ErrNoRows {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(raw, &c)
	return c, err
}
func (d *DB) SaveKBConfig(ctx context.Context, c kb.Config) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, `INSERT INTO poc_library_config(singleton,body) VALUES(true,$1::jsonb) ON CONFLICT(singleton) DO UPDATE SET body=EXCLUDED.body`, raw)
	return err
}

// Explicit JSON transfer preserves existing human edits and never transfers a
// live finding relation between databases whose numeric identities may collide.
func (d *DB) KBImportEntries(ctx context.Context, entries []kb.Entry) (int, error) {
	if len(entries) > 10000 {
		return 0, fmt.Errorf("at most 10000 entries per import")
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	count := 0
	for _, entry := range entries {
		if entry.SourceFindingID != 0 {
			entry.OriginFindingID = entry.SourceFindingID
			entry.SourceFindingID = 0
			entry.SourceEvidenceVersion = 0
		}
		if err = entry.Validate(); err != nil {
			return 0, err
		}
		raw, err := json.Marshal(entry)
		if err != nil {
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO kb_entries(code,body,polarity,hit_count,used_on) VALUES($1,$2::jsonb,$3,$4,$5) ON CONFLICT(code) DO NOTHING`, entry.Code, raw, entry.Polarity, max(entry.HitCount, 0), entry.UsedOn)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		count += int(n)
	}
	return count, tx.Commit()
}

func kbClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// CaptureVerifiedPOCs snapshots BaaRai's current verified findings without
// changing their evidence or verdict. Every evidence version has a stable code;
// re-running cannot overwrite a human-edited entry or inflate its reuse count.
func (d *DB) CaptureVerifiedPOCs(ctx context.Context, taskID int64, after time.Time, limit int) (int, error) {
	if limit <= 0 || limit > 100 {
		limit = 8
	}
	rows, err := d.QueryContext(ctx, `SELECT f.id,COALESCE(f.task_id,0),f.evidence_version,COALESCE(f.name,''),f.vulnclass,COALESCE(f.summary,''),COALESCE(f.evidence,''),COALESCE(f.report,''),f.verification_status
 FROM findings f WHERE ($1::bigint=0 OR f.task_id=$1) AND f.created_at >= $2
 AND f.verification_status IN ('verified','false_positive') AND f.status NOT IN ('ignored','duplicate')
 AND (f.status<>'false_positive' OR f.verification_status='false_positive')
 AND octet_length(COALESCE(NULLIF(f.report,''),f.evidence,'')) BETWEEN 1 AND $3
 AND NOT EXISTS(SELECT 1 FROM kb_entries k WHERE k.source_finding_id=f.id AND k.body->>'source_evidence_version'=f.evidence_version::text)
 ORDER BY f.id LIMIT $4`, taskID, after, kb.MaxContent, limit)
	if err != nil {
		return 0, err
	}
	type item struct {
		id, task, version                                       int64
		name, category, summary, evidence, report, verification string
	}
	items := []item{}
	for rows.Next() {
		var v item
		if err = rows.Scan(&v.id, &v.task, &v.version, &v.name, &v.category, &v.summary, &v.evidence, &v.report, &v.verification); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, v := range items {
		body := strings.TrimSpace(v.report)
		if body == "" {
			body = v.evidence
		}
		category := "methodology"
		for _, c := range kb.Categories {
			if c == v.category {
				category = c
			}
		}
		title := v.name
		if title == "" {
			title = v.summary
		}
		title = kbClip(title, 800)
		if title == "" {
			title = fmt.Sprintf("Finding %d", v.id)
		}
		polarity := "positive"
		if v.verification == "false_positive" {
			polarity = "negative"
		}
		entry := kb.Entry{Code: fmt.Sprintf("finding-%d-v%d", v.id, v.version), Title: title, Category: category, Kind: "poc", Content: body, Description: kbClip(v.summary, 64<<10), Verified: true, VerifiedNote: kbClip(fmt.Sprintf("BaaRai finding#%d evidence_version=%d verdict=%s; %s", v.id, v.version, v.verification, v.evidence), 8192), Polarity: polarity, Source: "task", CreatedBy: "kb_curator", EngagementID: fmt.Sprint(v.task), SourceFindingID: v.id, SourceEvidenceVersion: v.version}
		_, created, err := d.KBInsertIfAbsent(ctx, entry)
		if errors.Is(err, ErrKBSourceStale) {
			continue
		}
		if err != nil {
			return count, err
		}
		if created {
			count++
		}
	}
	return count, nil
}
