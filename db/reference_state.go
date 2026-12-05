package db

import (
	"context"
	"database/sql"
	"strings"

	"github.com/hexsen929/openai/docrefs"
)

// This predicate follows the native archive queue's row lock and states. Failed
// exports can be edited again; cold/restoring/deleting tasks cannot serve data.
const referenceTaskAliveSQL = `deleted_at IS NULL AND archived_at IS NULL AND NOT EXISTS(SELECT 1 FROM task_archives a WHERE a.task_id=tasks.id AND a.state<>'archive_failed')`

func lockReferenceTaskTx(ctx context.Context, tx *sql.Tx, taskID int64) error {
	if taskID == 0 {
		return nil
	}
	if taskID < 0 {
		return docrefs.ErrInput
	}
	var id int64
	return tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND `+referenceTaskAliveSQL+` FOR SHARE`, taskID).Scan(&id)
}
func referenceLikePattern(s string) string {
	return "%" + strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(s) + "%"
}

func (d *DB) ReferenceDocumentForTask(ctx context.Context, id, taskID int64) (*docrefs.Document, error) {
	if err := liveReferenceTask(ctx, d, taskID); err != nil {
		return nil, err
	}
	return scanReference(d.QueryRowContext(ctx, `SELECT `+referenceCols+` FROM reference_docs d CROSS JOIN reference_config c WHERE d.id=$1 AND (d.task_id IS NULL OR d.task_id=$2) AND ($2::bigint=0 OR EXISTS(SELECT 1 FROM tasks WHERE id=$2 AND `+referenceTaskAliveSQL+`))`, id, taskID))
}

// pgvector is optional and is never installed automatically. Runtime creation
// is only for the fixed feature-owned table after the operator installs it.
func (d *DB) EnsureReferenceVectors(ctx context.Context) (bool, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = coordinateWithSchemaMigration(tx); err != nil {
		return false, err
	}
	var installed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname='vector')`).Scan(&installed); err != nil {
		return false, err
	}
	if !installed {
		return false, nil
	}
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS reference_vectors (
 doc_id BIGINT NOT NULL,chunk_index INTEGER NOT NULL,epoch BIGINT NOT NULL,embedding vector NOT NULL,
 PRIMARY KEY(doc_id,chunk_index),FOREIGN KEY(doc_id,chunk_index) REFERENCES reference_chunks(doc_id,chunk_index) ON DELETE CASCADE)`)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
