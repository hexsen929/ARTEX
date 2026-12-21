package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type TaskExecutionPolicy struct {
	ID                    int64     `json:"id,omitempty"`
	TaskID                int64     `json:"task_id"`
	ExposureMode          string    `json:"exposure_mode"`
	EffectiveExposureMode string    `json:"effective_exposure_mode"`
	UpdatedAt             time.Time `json:"updated_at"`
}

func ValidExposureMode(value string) bool {
	switch value {
	case "inherit", "direct", "prefer_proxy", "require_proxy":
		return true
	}
	return false
}

func (d *DB) TaskExecutionPolicy(ctx context.Context, taskID int64) (TaskExecutionPolicy, error) {
	p := TaskExecutionPolicy{TaskID: taskID, ExposureMode: "inherit", EffectiveExposureMode: "direct"}
	err := d.QueryRowContext(ctx, `SELECT id,exposure_mode,updated_at FROM task_execution_policy WHERE task_id=$1`, taskID).Scan(&p.ID, &p.ExposureMode, &p.UpdatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	p.EffectiveExposureMode = p.ExposureMode
	if p.ExposureMode == "inherit" {
		var global string
		err = d.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='exposure_mode'`).Scan(&global)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return p, err
		}
		if ValidExposureMode(global) && global != "inherit" {
			p.EffectiveExposureMode = global
		} else {
			p.EffectiveExposureMode = "direct"
		}
	}
	return p, nil
}
func (d *DB) SetTaskExposureMode(ctx context.Context, taskID int64, mode string) (TaskExecutionPolicy, error) {
	mode = strings.TrimSpace(mode)
	if taskID <= 0 || !ValidExposureMode(mode) {
		return TaskExecutionPolicy{}, errors.New("exposure_mode must be inherit, direct, prefer_proxy, or require_proxy")
	}
	_, err := d.ExecContext(ctx, `INSERT INTO task_execution_policy(task_id,exposure_mode) SELECT id,$2 FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL ON CONFLICT(task_id) DO UPDATE SET exposure_mode=EXCLUDED.exposure_mode,updated_at=now()`, taskID, mode)
	if err != nil {
		return TaskExecutionPolicy{}, err
	}
	return d.TaskExecutionPolicy(ctx, taskID)
}
