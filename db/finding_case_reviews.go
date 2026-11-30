package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

var ErrFindingCaseReviewBusy = errors.New("a finding case review is already queued or running for this task")
var ErrFindingCaseReviewScope = errors.New("finding review selection, source evidence or lifecycle changed")

type FindingCaseReview struct {
	ConversationID int64           `json:"conversation_id"`
	TaskID         int64           `json:"task_id,string"`
	State          string          `json:"state"`
	FindingIDs     []int64         `json:"finding_ids"`
	ReviewedIDs    []int64         `json:"reviewed_ids"`
	Fingerprints   json.RawMessage `json:"-"`
	Conclusion     json.RawMessage `json:"conclusion"`
	Error          string          `json:"error"`
}

const findingReviewFingerprintSQL = `SELECT COALESCE(jsonb_object_agg(id::text,md5(jsonb_build_array(task_id,node_id,vulnclass,name,severity,summary,evidence,report,status,report_state,evidence_version,report_evidence_version,verification_status,verification_note,poe_level,counterevidence,confidence_rationale,reproduction,asset_ids)::text)),'{}'::jsonb) FROM findings WHERE task_id=$1 AND id IN (SELECT jsonb_array_elements_text($2::jsonb)::bigint)`

func reviewFingerprintsTx(ctx context.Context, tx *sql.Tx, task int64, ids []int64) (json.RawMessage, error) {
	raw, _ := json.Marshal(ids)
	var out json.RawMessage
	err := tx.QueryRowContext(ctx, findingReviewFingerprintSQL, task, string(raw)).Scan(&out)
	return out, err
}
func scanFindingReview(row interface{ Scan(...any) error }) (*FindingCaseReview, error) {
	out := new(FindingCaseReview)
	var ids, reads []byte
	err := row.Scan(&out.ConversationID, &out.TaskID, &out.State, &ids, &out.Fingerprints, &reads, &out.Conclusion, &out.Error)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(ids, &out.FindingIDs) != nil || json.Unmarshal(reads, &out.ReviewedIDs) != nil {
		return nil, ErrFindingCaseReviewScope
	}
	return out, nil
}

const reviewCols = `conversation_id,task_id,state,finding_ids,source_fingerprints,reviewed_ids,conclusion,error`

func (d *DB) FindingCaseReview(ctx context.Context, conv int64) (*FindingCaseReview, error) {
	row, err := scanFindingReview(d.QueryRowContext(ctx, `SELECT `+reviewCols+` FROM finding_case_review_runs WHERE conversation_id=$1`, conv))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return row, err
}
func (d *DB) CreateFindingCaseReview(ctx context.Context, task int64, ids []int64) (*FindingCaseReview, error) {
	if task < 1 || len(ids) == 0 || len(ids) > 100 {
		return nil, ErrFindingCaseReviewScope
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	if ids[0] < 1 || len(slices.Compact(slices.Clone(ids))) != len(ids) {
		return nil, ErrFindingCaseReviewScope
	}
	var conv int64
	err := d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		if err := LockTaskEvidenceTx(tx, task); err != nil {
			return err
		}
		var active int
		if err := tx.QueryRow(`SELECT count(*) FROM finding_case_review_runs WHERE state IN ('queued','running')`).Scan(&active); err != nil {
			return err
		}
		if active >= 32 {
			return ErrFindingCaseReviewBusy
		}
		var busy bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_case_review_runs WHERE task_id=$1 AND state IN ('queued','running'))`, task).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return ErrFindingCaseReviewBusy
		}
		fingerprints, err := reviewFingerprintsTx(ctx, tx, task, ids)
		if err != nil {
			return err
		}
		var source map[string]string
		if json.Unmarshal(fingerprints, &source) != nil || len(source) != len(ids) {
			return ErrFindingCaseReviewScope
		}
		if err = tx.QueryRow(`INSERT INTO conversations(agent_key,title) VALUES('reporter',$1) RETURNING id`, fmt.Sprintf("Finding case review · task#%d", task)).Scan(&conv); err != nil {
			return err
		}
		raw, _ := json.Marshal(ids)
		_, err = tx.Exec(`INSERT INTO finding_case_review_runs(conversation_id,task_id,finding_ids,source_fingerprints) VALUES($1,$2,$3::jsonb,$4::jsonb)`, conv, task, string(raw), string(fingerprints))
		return err
	})
	if err != nil {
		return nil, err
	}
	return d.FindingCaseReview(ctx, conv)
}
func (d *DB) ClaimFindingCaseReview(ctx context.Context) (*FindingCaseReview, error) {
	var out *FindingCaseReview
	err := d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		var conv int64
		err := tx.QueryRow(`SELECT conversation_id FROM finding_case_review_runs WHERE state='queued' ORDER BY conversation_id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&conv)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		row, err := scanFindingReview(tx.QueryRow(`SELECT `+reviewCols+` FROM finding_case_review_runs WHERE conversation_id=$1`, conv))
		if err != nil {
			return err
		}
		if err = validateFindingReviewTx(ctx, tx, row, false); err != nil {
			_, e := tx.Exec(`UPDATE finding_case_review_runs SET state='failed',error=$2,updated_at=now() WHERE conversation_id=$1`, conv, err.Error())
			return e
		}
		if _, err = tx.Exec(`UPDATE finding_case_review_runs SET state='running',updated_at=now() WHERE conversation_id=$1`, conv); err != nil {
			return err
		}
		row.State = "running"
		out = row
		return nil
	})
	return out, err
}
func validateFindingReviewTx(ctx context.Context, tx *sql.Tx, row *FindingCaseReview, running bool) error {
	if running && row.State != "running" {
		return ErrFindingCaseReviewScope
	}
	if err := LockTaskEvidenceTx(tx, row.TaskID); err != nil {
		return err
	}
	fingerprints, err := reviewFingerprintsTx(ctx, tx, row.TaskID, row.FindingIDs)
	if err != nil {
		return err
	}
	var same bool
	if err = tx.QueryRow(`SELECT $1::jsonb=$2::jsonb`, string(fingerprints), string(row.Fingerprints)).Scan(&same); err != nil {
		return err
	}
	if !same {
		return ErrFindingCaseReviewScope
	}
	return nil
}
func (d *DB) ValidateFindingCaseReview(ctx context.Context, conv int64) (*FindingCaseReview, error) {
	var row *FindingCaseReview
	err := d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		var err error
		row, err = scanFindingReview(tx.QueryRow(`SELECT `+reviewCols+` FROM finding_case_review_runs WHERE conversation_id=$1 FOR UPDATE`, conv))
		if err != nil {
			return err
		}
		return validateFindingReviewTx(ctx, tx, row, true)
	})
	return row, err
}
func (d *DB) FinishFindingCaseReview(ctx context.Context, conv int64, state, reason string) error {
	if state != "done" && state != "failed" && state != "stopped" {
		return ErrFindingCaseReviewScope
	}
	_, err := d.ExecContext(ctx, `UPDATE finding_case_review_runs SET state=$2,error=$3,updated_at=now() WHERE conversation_id=$1 AND state IN ('queued','running')`, conv, state, reason)
	return err
}

type findingReviewScopeKey struct{}

func WithFindingReviewScope(ctx context.Context, conv int64) context.Context {
	return context.WithValue(ctx, findingReviewScopeKey{}, conv)
}
func guardFindingReviewTx(ctx context.Context, tx *sql.Tx) error {
	conv, _ := ctx.Value(findingReviewScopeKey{}).(int64)
	if conv == 0 {
		return nil
	}
	row, err := scanFindingReview(tx.QueryRow(`SELECT `+reviewCols+` FROM finding_case_review_runs WHERE conversation_id=$1 FOR UPDATE`, conv))
	if err != nil {
		return err
	}
	if string(row.Conclusion) != "{}" {
		return ErrFindingCaseReviewScope
	}
	return validateFindingReviewTx(ctx, tx, row, true)
}

func checkReviewSelectedFindingsTx(ctx context.Context, tx *sql.Tx, ids []int64) error {
	conv, _ := ctx.Value(findingReviewScopeKey{}).(int64)
	if conv == 0 {
		return nil
	}
	var raw []byte
	if err := tx.QueryRow(`SELECT finding_ids FROM finding_case_review_runs WHERE conversation_id=$1`, conv).Scan(&raw); err != nil {
		return err
	}
	var selected []int64
	if json.Unmarshal(raw, &selected) != nil {
		return ErrFindingCaseReviewScope
	}
	for _, id := range ids {
		if !slices.Contains(selected, id) {
			return ErrFindingCaseReviewScope
		}
	}
	return nil
}
