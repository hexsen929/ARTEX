package db

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/hexsen929/openai/docrefs"
)

func (d *DB) ReferenceConfig(ctx context.Context) (docrefs.Config, error) {
	var c docrefs.Config
	err := d.QueryRowContext(ctx, `SELECT enabled,base_url,model,dimension,api_key,epoch,to_regclass('reference_vectors') IS NOT NULL FROM reference_config WHERE singleton`).Scan(&c.Enabled, &c.BaseURL, &c.Model, &c.Dimension, &c.APIKey, &c.Epoch, &c.VectorAvailable)
	if err != nil {
		return c, err
	}
	c.APIKey, err = openSecret(colReferenceKey, c.APIKey)
	c.HasKey = c.APIKey != ""
	return c, err
}

func (d *DB) SaveReferenceConfig(ctx context.Context, c docrefs.Config, key *string) (docrefs.Config, error) {
	if key != nil {
		c.APIKey = *key
	}
	if err := c.Validate(); err != nil {
		return c, err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	var oldURL, cipher string
	var epoch int64
	if err = tx.QueryRowContext(ctx, `SELECT base_url,api_key,epoch FROM reference_config WHERE singleton FOR UPDATE`).Scan(&oldURL, &cipher, &epoch); err != nil {
		return c, err
	}
	if epoch != c.Epoch {
		return c, docrefs.ErrConflict
	}
	if key == nil && cipher != "" && strings.TrimRight(c.BaseURL, "/") != strings.TrimRight(oldURL, "/") {
		return c, docrefs.ErrInput
	}
	if key != nil {
		cipher, err = sealSecret(colReferenceKey, *key)
	} else if cipher != "" && !isSealed(colReferenceKey, cipher) {
		cipher, err = sealSecret(colReferenceKey, cipher)
	}
	if err != nil {
		return c, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE reference_config SET enabled=$1,base_url=$2,model=$3,dimension=$4,api_key=$5,epoch=epoch+1 WHERE singleton`, c.Enabled, c.BaseURL, c.Model, c.Dimension, cipher); err != nil {
		return c, err
	}
	if err = tx.Commit(); err != nil {
		return c, err
	}
	return d.ReferenceConfig(ctx)
}

func liveReferenceTask(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, taskID int64) error {
	if taskID == 0 {
		return nil
	}
	if taskID < 0 {
		return docrefs.ErrInput
	}
	var alive bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL AND NOT EXISTS(SELECT 1 FROM task_archives a WHERE a.task_id=tasks.id AND a.state<>'archive_failed'))`, taskID).Scan(&alive)
	if err != nil {
		return err
	}
	if !alive {
		return sql.ErrNoRows
	}
	return nil
}

func (d *DB) SaveReferenceDocument(ctx context.Context, doc docrefs.Document) (*docrefs.Document, error) {
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	chunks, err := docrefs.Chunk(doc.Content)
	if err != nil {
		return nil, err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if doc.TaskID > 0 {
		if err = lockReferenceTaskTx(ctx, tx, doc.TaskID); err != nil {
			return nil, err
		}
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7337741041)`); err != nil {
		return nil, err
	}
	if doc.TaskID > 0 {
		var id int64
		if err = tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR SHARE`, doc.TaskID).Scan(&id); err != nil {
			return nil, err
		}
	}
	if doc.ID > 0 {
		var version, taskID int64
		if err = tx.QueryRowContext(ctx, `SELECT version,COALESCE(task_id,0) FROM reference_docs WHERE id=$1 FOR UPDATE`, doc.ID).Scan(&version, &taskID); err != nil {
			return nil, err
		}
		if version != doc.Version || taskID != doc.TaskID {
			return nil, docrefs.ErrConflict
		}
	}
	var count, size, totalChunks int
	if err = tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(sum(octet_length(content)),0),COALESCE(sum(chunks),0) FROM reference_docs WHERE id<>$1`, doc.ID).Scan(&count, &size, &totalChunks); err != nil {
		return nil, err
	}
	if count >= docrefs.MaxDocuments || size+len(doc.Content) > docrefs.MaxLibraryBytes || totalChunks+len(chunks) > docrefs.MaxLibraryChunks {
		return nil, docrefs.ErrQuota
	}
	if doc.ID == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO reference_docs(task_id,title,category,content,file_name,chunks) VALUES(NULLIF($1,0),$2,$3,$4,$5,$6) RETURNING id,version`, doc.TaskID, doc.Title, doc.Category, doc.Content, doc.FileName, len(chunks)).Scan(&doc.ID, &doc.Version)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE reference_docs SET title=$2,category=$3,content=$4,file_name=$5,chunks=$6,version=version+1,indexed_epoch=0,updated_at=now() WHERE id=$1 RETURNING version`, doc.ID, doc.Title, doc.Category, doc.Content, doc.FileName, len(chunks)).Scan(&doc.Version)
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM reference_chunks WHERE doc_id=$1`, doc.ID); err != nil {
		return nil, err
	}
	for i, chunk := range chunks {
		if _, err = tx.ExecContext(ctx, `INSERT INTO reference_chunks(doc_id,chunk_index,content) VALUES($1,$2,$3)`, doc.ID, i, chunk); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return d.ReferenceDocument(ctx, doc.ID)
}

const referenceCols = `d.id,COALESCE(d.task_id,0),d.title,d.category,d.content,d.file_name,d.version,octet_length(d.content),d.chunks,(d.indexed_epoch=c.epoch AND c.enabled)`

func scanReference(row interface{ Scan(...any) error }) (*docrefs.Document, error) {
	var doc docrefs.Document
	err := row.Scan(&doc.ID, &doc.TaskID, &doc.Title, &doc.Category, &doc.Content, &doc.FileName, &doc.Version, &doc.Bytes, &doc.Chunks, &doc.Indexed)
	return &doc, err
}
func (d *DB) ReferenceDocument(ctx context.Context, id int64) (*docrefs.Document, error) {
	return scanReference(d.QueryRowContext(ctx, `SELECT `+referenceCols+` FROM reference_docs d CROSS JOIN reference_config c WHERE d.id=$1`, id))
}

func (d *DB) ReferenceDocuments(ctx context.Context, taskID int64, all bool) ([]docrefs.Document, error) {
	if err := liveReferenceTask(ctx, d, taskID); err != nil {
		return nil, err
	}
	rows, err := d.QueryContext(ctx, `SELECT `+strings.Replace(referenceCols, "d.content,", "'',", 1)+` FROM reference_docs d CROSS JOIN reference_config c WHERE $2 OR d.task_id IS NULL OR d.task_id=$1 ORDER BY d.id DESC LIMIT 256`, taskID, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []docrefs.Document{}
	for rows.Next() {
		doc, err := scanReference(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *doc)
	}
	return out, rows.Err()
}

func (d *DB) DeleteReferenceDocument(ctx context.Context, id, version int64) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var taskID int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(task_id,0) FROM reference_docs WHERE id=$1`, id).Scan(&taskID); err != nil {
		return err
	}
	if taskID > 0 {
		if err = lockReferenceTaskTx(ctx, tx, taskID); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM reference_docs WHERE id=$1 AND version=$2`, id, version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return docrefs.ErrConflict
	}
	return tx.Commit()
}

func (d *DB) ReferenceChunks(ctx context.Context, id int64) ([]string, error) {
	rows, err := d.QueryContext(ctx, `SELECT content FROM reference_chunks WHERE doc_id=$1 ORDER BY chunk_index`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func vectorLiteral(v []float32) string {
	b := make([]string, len(v))
	for i, x := range v {
		b[i] = strconv.FormatFloat(float64(x), 'g', -1, 32)
	}
	return "[" + strings.Join(b, ",") + "]"
}

// Index publication checks both the document version and embedding settings.
// An edit/deletion/model change cannot publish a stale vector snapshot.
func (d *DB) PublishReferenceVectors(ctx context.Context, doc docrefs.Document, c docrefs.Config, vecs [][]float32) error {
	if len(vecs) != doc.Chunks {
		return docrefs.ErrInput
	}
	for _, v := range vecs {
		if !docrefs.ValidVector(v, c.Dimension) {
			return docrefs.ErrInput
		}
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if doc.TaskID > 0 {
		if err = lockReferenceTaskTx(ctx, tx, doc.TaskID); err != nil {
			return err
		}
	}
	var epoch, version, storedTask int64
	var dimension, chunkCount int
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT epoch,enabled,dimension FROM reference_config WHERE singleton FOR SHARE`).Scan(&epoch, &enabled, &dimension); err != nil {
		return err
	}
	if epoch != c.Epoch || !enabled || dimension != c.Dimension {
		return docrefs.ErrConflict
	}
	if err = tx.QueryRowContext(ctx, `SELECT version,COALESCE(task_id,0),chunks FROM reference_docs WHERE id=$1 FOR UPDATE`, doc.ID).Scan(&version, &storedTask, &chunkCount); err != nil {
		return err
	}
	if version != doc.Version || storedTask != doc.TaskID || chunkCount != len(vecs) {
		return docrefs.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM reference_vectors WHERE doc_id=$1`, doc.ID); err != nil {
		return err
	}
	for i, v := range vecs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO reference_vectors(doc_id,chunk_index,epoch,embedding) VALUES($1,$2,$3,$4::vector)`, doc.ID, i, c.Epoch, vectorLiteral(v)); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE reference_docs SET indexed_epoch=$2 WHERE id=$1`, doc.ID, c.Epoch); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) SearchReference(ctx context.Context, taskID int64, query string, limit int, c docrefs.Config, vector []float32) ([]docrefs.Hit, error) {
	if taskID < 0 || strings.TrimSpace(query) == "" || !docrefs.ValidText(query, 1000) || limit < 1 || limit > 8 {
		return nil, docrefs.ErrInput
	}
	if err := liveReferenceTask(ctx, d, taskID); err != nil {
		return nil, err
	}
	where := ` (d.task_id IS NULL OR d.task_id=$1) AND ($1::bigint=0 OR EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND ` + referenceTaskAliveSQL + `)) AND (d.task_id IS NULL OR EXISTS(SELECT 1 FROM tasks WHERE id=d.task_id AND ` + referenceTaskAliveSQL + `))`
	args := []any{taskID}
	score := "0"
	join := ""
	clauses := []string{}
	if vector != nil {
		if !docrefs.ValidVector(vector, c.Dimension) {
			return nil, docrefs.ErrInput
		}
		args = append(args, c.Epoch, vectorLiteral(vector))
		join = ` JOIN reference_vectors v ON v.doc_id=k.doc_id AND v.chunk_index=k.chunk_index CROSS JOIN reference_config cfg`
		where += ` AND v.epoch=$2 AND d.indexed_epoch=$2 AND cfg.epoch=$2 AND cfg.enabled AND vector_dims(v.embedding)=` + strconv.Itoa(c.Dimension)
		score = `1-(v.embedding <=> $3::vector)`
	} else {
		terms := strings.Fields(strings.TrimSpace(query))
		if len(terms) > 8 {
			terms = terms[:8]
		}
		scores := []string{}
		for _, term := range terms {
			args = append(args, referenceLikePattern(term))
			n := len(args)
			expr := fmt.Sprintf(`(d.title ILIKE $%[1]d OR d.category ILIKE $%[1]d OR k.content ILIKE $%[1]d)`, n)
			clauses = append(clauses, expr)
			scores = append(scores, `CASE WHEN `+expr+` THEN 1 ELSE 0 END`)
		}
		where += ` AND (` + strings.Join(clauses, ` OR `) + `)`
		score = strings.Join(scores, "+")
	}
	args = append(args, limit)
	rows, err := d.QueryContext(ctx, `SELECT d.id,d.version,k.chunk_index,COALESCE(d.task_id,0),d.title,k.content,`+score+` AS score FROM reference_chunks k JOIN reference_docs d ON d.id=k.doc_id`+join+` WHERE `+where+` ORDER BY score DESC,d.id DESC,k.chunk_index LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []docrefs.Hit{}
	for rows.Next() {
		var h docrefs.Hit
		if err = rows.Scan(&h.DocID, &h.Version, &h.Chunk, &h.TaskID, &h.Title, &h.Content, &h.Score); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Counters contain no query text or document bodies and cannot grow per search.
func (d *DB) CountReferenceRetrieval(ctx context.Context, hits []docrefs.Hit) {
	for _, h := range hits {
		_, _ = d.ExecContext(ctx, `UPDATE reference_docs SET retrievals=retrievals+1 WHERE id=$1 AND version=$2`, h.DocID, h.Version)
	}
}
