package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ReopenFindingFromFact records an explicit contradiction to a previous false
// positive. Unrelated observations never match by host alone. Evidence remains
// immutable and an independent verifier makes the next positive/negative decision.
func (s *ExplorationStore) ReopenFindingFromEvidenceNode(ctx context.Context, sourceNodeID, findingID int64) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var taskID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE exploration_id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR UPDATE`, s.expID).Scan(&taskID); err != nil {
		return false, err
	}
	var prior bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM finding_reopen_events WHERE task_id=$1 AND finding_id=$2 AND source_node_id=$3)`, taskID, findingID, sourceNodeID).Scan(&prior); err != nil {
		return false, err
	}
	if prior {
		return false, nil
	}
	var eligible bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM findings f JOIN exploration_nodes n ON n.id=$3 AND n.exploration_id=$1
 WHERE f.id=$2 AND f.task_id=$4 AND n.kind IN ('fact','finding') AND n.state='confirmed'
 AND (n.kind='finding' OR (n.payload->>'confidence'='observed' AND n.payload->>'provenance' IN ('recorded_activity','operator_input') AND n.payload->>'source' IN ('target_response','tool_output','operator_input'))) 
 AND length(trim(COALESCE(n.payload->>'evidence',n.payload#>>'{evidence,poc}',n.payload->>'summary','')))>=12
 AND n.created_at>f.disposition_changed_at AND trim(COALESCE(n.payload->>'evidence',n.payload#>>'{evidence,poc}',n.payload->>'summary',''))<>trim(f.evidence)
 AND (f.status='false_positive' OR (f.status IN ('pending','in_progress','confirmed') AND f.verification_status='false_positive'))
 AND f.asset_ids<>'[]'::jsonb AND EXISTS(SELECT 1 FROM exploration_anchors a WHERE a.node_id=n.id AND f.asset_ids @> to_jsonb(ARRAY[a.asset_id])))`, s.expID, findingID, sourceNodeID, taskID).Scan(&eligible); err != nil {
		return false, err
	}
	if !eligible {
		return false, errors.New("reopening needs a newer verified fact or finding explicitly contradicting a false-positive finding in this task, with overlapping affected assets")
	}
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM findings WHERE id=$1 FOR UPDATE`, findingID).Scan(&status); err != nil {
		return false, err
	}
	if status == FindingFalsePositive {
		if _, _, _, _, err := SetFindingStatusTx(ctx, tx, findingID, FindingPending); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE findings SET verification_status='unverified',verification_note=$2,evidence_version=evidence_version+1 WHERE id=$1`, findingID, fmt.Sprintf("new verified evidence node #%d contradicts previous false-positive conclusion; independent review pending", sourceNodeID)); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE exploration_nodes SET state='confirmed',completed_at=NULL,content_version=content_version+1 WHERE id=(SELECT node_id FROM findings WHERE id=$1)`, findingID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE finding_checks SET status='stopped',error='superseded by newer verified evidence',finished_at=now() WHERE finding_id=$1 AND status IN ('pending','running')`, findingID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO finding_reopen_events(task_id,finding_id,source_node_id,source_disposition_at) SELECT $1,$2,$3,disposition_changed_at FROM findings WHERE id=$2 ON CONFLICT DO NOTHING`, taskID, findingID, sourceNodeID); err != nil {
		return false, err
	}
	if err := syncLessonsForFindingTx(ctx, tx, findingID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

type FindingReopenEvent struct{ ID, TaskID, FindingID, SourceNodeID int64 }

func (d *DB) PendingFindingReopens(ctx context.Context) ([]FindingReopenEvent, error) {
	rows, err := d.QueryContext(ctx, `SELECT e.id,e.task_id,e.finding_id,e.source_node_id FROM finding_reopen_events e
 JOIN tasks t ON t.id=e.task_id AND t.deleted_at IS NULL AND t.archived_at IS NULL
 LEFT JOIN finding_checks c ON c.id=e.check_id
 WHERE e.check_id IS NULL OR ((c.status='stopped' OR (c.status='completed' AND c.verdict='inconclusive')) AND e.dispatch_count<3 AND e.last_dispatched_at<now()-interval '20 minutes') ORDER BY e.id LIMIT 25`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FindingReopenEvent{}
	for rows.Next() {
		var e FindingReopenEvent
		if err := rows.Scan(&e.ID, &e.TaskID, &e.FindingID, &e.SourceNodeID); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func (d *DB) MarkFindingReopenDispatched(ctx context.Context, id, checkID int64) error {
	result, err := d.ExecContext(ctx, `UPDATE finding_reopen_events e SET check_id=$2,dispatch_count=dispatch_count+1,last_dispatched_at=now() WHERE e.id=$1 AND EXISTS(SELECT 1 FROM finding_checks c WHERE c.id=$2 AND c.finding_id=e.finding_id)`, id, checkID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}
