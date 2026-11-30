package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var (
	ErrReportTemplateInput    = errors.New("invalid report template")
	ErrReportTemplateConflict = errors.New("report template changed; reload before retrying")
	ErrReportTemplateQuota    = errors.New("at most 32 report templates are allowed")
)

type ReportTemplateRow struct {
	ID      int64
	Version int64
	Body    json.RawMessage
}

func (d *DB) ReportTemplates(ctx context.Context) ([]ReportTemplateRow, error) {
	rows, err := d.QueryContext(ctx, `SELECT id,version,body FROM report_templates ORDER BY id LIMIT 32`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReportTemplateRow{}
	for rows.Next() {
		var row ReportTemplateRow
		if err := rows.Scan(&row.ID, &row.Version, &row.Body); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
func (d *DB) ReportTemplate(ctx context.Context, id, version int64) (ReportTemplateRow, error) {
	row := ReportTemplateRow{ID: id, Version: version}
	err := d.QueryRowContext(ctx, `SELECT body FROM report_templates WHERE id=$1 AND version=$2`, id, version).Scan(&row.Body)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrReportTemplateConflict
	}
	return row, err
}
func (d *DB) SaveReportTemplate(ctx context.Context, row ReportTemplateRow) (ReportTemplateRow, error) {
	var object map[string]json.RawMessage
	if row.ID < 0 || row.Version < 0 || len(row.Body) > 400000 || json.Unmarshal(row.Body, &object) != nil || object == nil {
		return row, ErrReportTemplateInput
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return row, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7337741026)`); err != nil {
		return row, err
	}
	if row.ID == 0 {
		if row.Version != 0 {
			return row, ErrReportTemplateInput
		}
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM report_templates`).Scan(&count); err != nil {
			return row, err
		}
		if count >= 32 {
			return row, ErrReportTemplateQuota
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO report_templates(body) VALUES($1::jsonb) RETURNING id,version`, string(row.Body)).Scan(&row.ID, &row.Version)
	} else {
		err = tx.QueryRowContext(ctx, `UPDATE report_templates SET body=$2::jsonb,version=version+1,updated_at=now() WHERE id=$1 AND version=$3 RETURNING version`, row.ID, string(row.Body), row.Version).Scan(&row.Version)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return row, ErrReportTemplateConflict
	}
	if err != nil {
		return row, err
	}
	return row, tx.Commit()
}
func (d *DB) DeleteReportTemplate(ctx context.Context, id, version int64) error {
	res, err := d.ExecContext(ctx, `DELETE FROM report_templates WHERE id=$1 AND version=$2`, id, version)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrReportTemplateConflict
	}
	return nil
}
