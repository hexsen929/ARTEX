package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hexsen929/openai/kb"
)

var ErrKBEditConflict = errors.New("knowledge entry changed; read kb_get again before applying an explicit update")

// KBUpdate is an explicit editorial merge, separate from automatic capture and
// insert-if-absent import. The caller must present the exact timestamp obtained
// from KBGet. A concurrent edit or reuse invalidates it; no field is overwritten.
func (d *DB) KBUpdate(ctx context.Context, code, expectedUpdatedAt string, patch kb.EntryPatch) (kb.Entry, error) {
	var e kb.Entry
	expected, err := time.Parse(time.RFC3339Nano, expectedUpdatedAt)
	if err != nil || strings.TrimSpace(code) == "" || code != kb.Slug(code) {
		return e, fmt.Errorf("exact code and expected_updated_at from kb_get are required")
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	var raw []byte
	var created, updated time.Time
	var id, hits int64
	var polarity, usedOn string
	if err = tx.QueryRowContext(ctx, `SELECT id,body,polarity,hit_count,used_on,created_at,updated_at FROM kb_entries WHERE code=$1`, code).Scan(&id, &raw, &polarity, &hits, &usedOn, &created, &updated); err != nil {
		return e, err
	}
	if !updated.Equal(expected) {
		return e, ErrKBEditConflict
	}
	if err = json.Unmarshal(raw, &e); err != nil {
		return e, err
	}
	e.ID, e.Code, e.Polarity, e.HitCount, e.UsedOn = id, code, polarity, hits, usedOn
	e.CreatedAt = created.Format(time.RFC3339Nano)
	e.UpdatedAt = updated.Format(time.RFC3339Nano)
	if e, err = kb.ApplyPatch(e, patch); err != nil {
		return e, err
	}
	// Match the ordinary writer's lock order (finding before KB row). The final
	// timestamp compare-and-set, rather than a stale unlocked read, fences edits.
	if e.SourceFindingID != 0 {
		var verdict, status string
		var version int64
		err = tx.QueryRowContext(ctx, `SELECT verification_status,status,evidence_version FROM findings WHERE id=$1 FOR SHARE`, e.SourceFindingID).Scan(&verdict, &status, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return e, ErrKBSourceStale
		}
		if err != nil {
			return e, err
		}
		valid := verdict == "verified" && status != "false_positive" || e.Polarity == "negative" && verdict == "false_positive"
		if status == "ignored" || status == "duplicate" || e.Verified && (!valid || e.SourceEvidenceVersion != version) {
			return e, ErrKBSourceStale
		}
	}
	body, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	err = tx.QueryRowContext(ctx, `UPDATE kb_entries SET body=$2::jsonb,polarity=$3,updated_at=GREATEST(clock_timestamp(),updated_at+interval '1 microsecond') WHERE code=$1 AND updated_at=$4 RETURNING updated_at`, code, body, e.Polarity, expected).Scan(&updated)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrKBEditConflict
	}
	if err != nil {
		return e, err
	}
	if err = tx.Commit(); err != nil {
		return e, err
	}
	e.UpdatedAt = updated.Format(time.RFC3339Nano)
	return e, nil
}
