package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrScheduleInput = errors.New("invalid calendar schedule input")
var ErrScheduleConflict = errors.New("calendar schedule changed; reload before retrying")

type TaskSchedule struct {
	ID               int64      `json:"id"`
	Version          int64      `json:"version"`
	Name             string     `json:"name"`
	Remark           string     `json:"remark"`
	Enabled          bool       `json:"enabled"`
	TimezoneMode     string     `json:"timezone_mode"`
	ScheduleType     string     `json:"schedule_type"`
	RunDate          string     `json:"run_date"`
	EndDate          string     `json:"end_date"`
	Weekdays         []int      `json:"weekdays"`
	StartTime        string     `json:"start_time"`
	EndTime          string     `json:"end_time"`
	StartImmediately bool       `json:"start_immediately"`
	Status           string     `json:"status"`
	LastWindowKey    string     `json:"last_window_key"`
	LastTransitionAt *time.Time `json:"last_transition_at,omitempty"`
	LastError        string     `json:"last_error"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	TaskIDs          []int64    `json:"task_ids"`
}
type TaskScheduleInput struct {
	Version          int64   `json:"version"`
	Name             string  `json:"name"`
	Remark           string  `json:"remark"`
	Enabled          bool    `json:"enabled"`
	TimezoneMode     string  `json:"timezone_mode"`
	ScheduleType     string  `json:"schedule_type"`
	RunDate          string  `json:"run_date"`
	EndDate          string  `json:"end_date"`
	Weekdays         []int   `json:"weekdays"`
	StartTime        string  `json:"start_time"`
	EndTime          string  `json:"end_time"`
	StartImmediately bool    `json:"start_immediately"`
	ArmPaused        bool    `json:"arm_paused"`
	TaskIDs          []int64 `json:"task_ids"`
}

const scheduleCols = `id,version,name,remark,enabled,timezone_mode,schedule_type,
 COALESCE(to_char(run_date,'YYYY-MM-DD'),''),COALESCE(to_char(end_date,'YYYY-MM-DD'),''),weekdays,
 to_char(start_time,'HH24:MI:SS'),COALESCE(to_char(end_time,'HH24:MI:SS'),''),start_immediately,status,last_window_key,
 last_transition_at,last_error,created_at,updated_at`

func scanSchedule(row interface{ Scan(...any) error }) (*TaskSchedule, error) {
	var s TaskSchedule
	var days []byte
	err := row.Scan(&s.ID, &s.Version, &s.Name, &s.Remark, &s.Enabled, &s.TimezoneMode, &s.ScheduleType, &s.RunDate, &s.EndDate, &days, &s.StartTime, &s.EndTime, &s.StartImmediately, &s.Status, &s.LastWindowKey, &s.LastTransitionAt, &s.LastError, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(days, &s.Weekdays); err != nil {
		return nil, err
	}
	if s.Weekdays == nil {
		s.Weekdays = []int{}
	}
	s.TaskIDs = []int64{}
	return &s, nil
}
func normalizeScheduleInput(in TaskScheduleInput) (TaskScheduleInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 240 || len(in.Remark) > 4000 || !utf8.ValidString(in.Name+in.Remark) || strings.ContainsRune(in.Name+in.Remark, 0) {
		return in, ErrScheduleInput
	}
	if in.TimezoneMode == "" {
		in.TimezoneMode = "beijing"
	}
	if in.TimezoneMode != "beijing" && in.TimezoneMode != "system" {
		return in, ErrScheduleInput
	}
	if in.ScheduleType != "once" && in.ScheduleType != "weekly" {
		return in, ErrScheduleInput
	}
	if _, err := time.Parse("15:04", in.StartTime); err != nil {
		return in, ErrScheduleInput
	}
	if in.EndTime != "" && in.EndTime != "24:00" {
		if _, err := time.Parse("15:04", in.EndTime); err != nil {
			return in, ErrScheduleInput
		}
	}
	if in.ScheduleType == "once" {
		start, err := time.Parse("2006-01-02", in.RunDate)
		if err != nil {
			return in, ErrScheduleInput
		}
		if in.EndDate != "" {
			end, err := time.Parse("2006-01-02", in.EndDate)
			if err != nil || end.Before(start) || end.Equal(start) && in.EndTime != "" && in.EndTime != "24:00" && in.EndTime <= in.StartTime {
				return in, ErrScheduleInput
			}
		}
		in.Weekdays = []int{}
	} else {
		if len(in.Weekdays) == 0 || len(in.Weekdays) > 7 {
			return in, ErrScheduleInput
		}
		days := map[int]bool{}
		for _, day := range in.Weekdays {
			if day < 1 || day > 7 || days[day] {
				return in, ErrScheduleInput
			}
			days[day] = true
		}
		in.Weekdays = append([]int(nil), in.Weekdays...)
		sort.Ints(in.Weekdays)
		in.RunDate = ""
		in.EndDate = ""
	}
	if len(in.TaskIDs) == 0 || len(in.TaskIDs) > 100 {
		return in, ErrScheduleInput
	}
	ids := map[int64]bool{}
	for _, id := range in.TaskIDs {
		if id <= 0 || ids[id] {
			return in, ErrScheduleInput
		}
		ids[id] = true
	}
	in.TaskIDs = append([]int64(nil), in.TaskIDs...)
	sort.Slice(in.TaskIDs, func(i, j int) bool { return in.TaskIDs[i] < in.TaskIDs[j] })
	return in, nil
}
func ValidateTaskScheduleInput(in TaskScheduleInput) error {
	_, err := normalizeScheduleInput(in)
	return err
}
func (d *DB) SaveTaskSchedule(ctx context.Context, id int64, in TaskScheduleInput) (*TaskSchedule, error) {
	in, err := normalizeScheduleInput(in)
	if err != nil {
		return nil, err
	}
	if id > 0 && in.Version <= 0 {
		return nil, ErrScheduleInput
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Task row locks match native archive queueing. Bindings to cold/deleted tasks
	// fail before any configuration or arming change commits.
	for _, taskID := range in.TaskIDs {
		if err = lockReferenceTaskTx(ctx, tx, taskID); err != nil {
			return nil, err
		}
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_schedules`).Scan(&count); err != nil {
		return nil, err
	}
	if id == 0 && count >= 1000 {
		return nil, ErrScheduleInput
	}
	days, _ := json.Marshal(in.Weekdays)
	if string(days) == "null" {
		days = []byte("[]")
	}
	args := []any{in.Name, in.Remark, in.Enabled, in.TimezoneMode, in.ScheduleType, in.RunDate, in.EndDate, days, in.StartTime, in.EndTime, in.StartImmediately}
	var item *TaskSchedule
	if id == 0 {
		item, err = scanSchedule(tx.QueryRowContext(ctx, `INSERT INTO task_schedules(name,remark,enabled,timezone_mode,schedule_type,run_date,end_date,weekdays,start_time,end_time,start_immediately,status)
   VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::date,NULLIF($7,'')::date,$8::jsonb,$9::time,NULLIF($10,'')::time,$11,CASE WHEN $3 THEN 'waiting' ELSE 'paused' END) RETURNING `+scheduleCols, args...))
	} else {
		args = append(args, id, in.Version)
		item, err = scanSchedule(tx.QueryRowContext(ctx, `UPDATE task_schedules SET name=$1,remark=$2,enabled=$3,timezone_mode=$4,schedule_type=$5,
   run_date=NULLIF($6,'')::date,end_date=NULLIF($7,'')::date,weekdays=$8::jsonb,start_time=$9::time,end_time=NULLIF($10,'')::time,start_immediately=$11,
   status=CASE WHEN $3 THEN 'waiting' ELSE 'paused' END,last_window_key='',last_error='',version=version+1,updated_at=now()
   WHERE id=$12 AND version=$13 RETURNING `+scheduleCols, args...))
	}
	if err == sql.ErrNoRows {
		return nil, ErrScheduleConflict
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM task_schedule_tasks WHERE schedule_id=$1`, item.ID); err != nil {
		return nil, err
	}
	for _, taskID := range in.TaskIDs {
		if in.Enabled {
			if _, err = tx.ExecContext(ctx, `UPDATE tasks SET calendar_manual_until=NULL WHERE id=$1 AND calendar_manual_until IS NOT NULL`, taskID); err != nil {
				return nil, err
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO task_schedule_tasks(schedule_id,task_id) VALUES($1,$2)`, item.ID, taskID); err != nil {
			return nil, err
		}
		if in.Enabled && in.ArmPaused {
			if _, err = tx.ExecContext(ctx, `UPDATE tasks SET calendar_paused=true,calendar_manual_until=NULL WHERE id=$1 AND paused AND status NOT IN ('done','failed','timeout')`, taskID); err != nil {
				return nil, err
			}
		}
	}
	item.TaskIDs = in.TaskIDs
	action := "created"
	if id > 0 {
		action = "updated"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO task_schedule_history(schedule_id,action,success,message) VALUES($1,$2,true,'configuration saved')`, item.ID, action); err != nil {
		return nil, err
	}
	return item, tx.Commit()
}
func (d *DB) GetTaskSchedule(id int64) (*TaskSchedule, error) {
	items, err := d.CalendarSchedules(context.Background(), 0)
	if err != nil {
		return nil, err
	}
	for _, s := range items {
		if s.ID == id {
			return s, nil
		}
	}
	return nil, sql.ErrNoRows
}

// One query materializes all bindings, avoiding a query per row and pool-deadlock
// when the connection count is one.
func (d *DB) CalendarSchedules(ctx context.Context, taskID int64) ([]*TaskSchedule, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+scheduleCols+`,COALESCE((SELECT jsonb_agg(b.task_id ORDER BY b.task_id) FROM task_schedule_tasks b WHERE b.schedule_id=task_schedules.id),'[]'::jsonb)
 FROM task_schedules WHERE ($1::bigint=0 OR EXISTS(SELECT 1 FROM task_schedule_tasks b WHERE b.schedule_id=task_schedules.id AND b.task_id=$1)) ORDER BY id LIMIT 1000`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*TaskSchedule{}
	for rows.Next() {
		var s TaskSchedule
		var days, ids []byte
		if err = rows.Scan(&s.ID, &s.Version, &s.Name, &s.Remark, &s.Enabled, &s.TimezoneMode, &s.ScheduleType, &s.RunDate, &s.EndDate, &days, &s.StartTime, &s.EndTime, &s.StartImmediately, &s.Status, &s.LastWindowKey, &s.LastTransitionAt, &s.LastError, &s.CreatedAt, &s.UpdatedAt, &ids); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(days, &s.Weekdays); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(ids, &s.TaskIDs); err != nil {
			return nil, err
		}
		out = append(out, &s)
	}
	return out, rows.Err()
}
func (d *DB) DeleteTaskSchedule(ctx context.Context, id, version int64) error {
	result, err := d.ExecContext(ctx, `DELETE FROM task_schedules WHERE id=$1 AND version=$2`, id, version)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrScheduleConflict
	}
	return nil
}
func (d *DB) TouchTaskSchedule(ctx context.Context, item *TaskSchedule, status, key, message string) error {
	result, err := d.ExecContext(ctx, `UPDATE task_schedules SET status=$3,last_window_key=$4,last_transition_at=now(),last_error=$5 WHERE id=$1 AND version=$2`, item.ID, item.Version, status, key, message)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrScheduleConflict
	}
	return nil
}

type ScheduleHistory struct {
	ID        int64     `json:"id"`
	TaskID    *int64    `json:"task_id,omitempty"`
	Action    string    `json:"action"`
	Success   bool      `json:"success"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

func (d *DB) RecordScheduleHistory(id, taskID int64, action string, success bool, message string) error {
	if len(message) > 2000 {
		message = message[:2000]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
	}
	_, err := d.Exec(`INSERT INTO task_schedule_history(schedule_id,task_id,action,success,message) VALUES($1,NULLIF($2,0),$3,$4,$5)`, id, taskID, action, success, message)
	return err
}
func (d *DB) ListScheduleHistory(id int64) ([]ScheduleHistory, error) {
	rows, err := d.Query(`SELECT id,task_id,action,success,message,created_at FROM task_schedule_history WHERE schedule_id=$1 ORDER BY id DESC LIMIT 100`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduleHistory{}
	for rows.Next() {
		var item ScheduleHistory
		if err = rows.Scan(&item.ID, &item.TaskID, &item.Action, &item.Success, &item.Message, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
func (d *DB) CalendarTaskState(ctx context.Context, id int64) (managed bool, manualUntil *time.Time, err error) {
	var until sql.NullTime
	err = d.QueryRowContext(ctx, `SELECT calendar_paused,calendar_manual_until FROM tasks WHERE id=$1 AND `+referenceTaskAliveSQL, id).Scan(&managed, &until)
	if until.Valid {
		manualUntil = &until.Time
	}
	return
}
func (d *DB) CalendarScheduleExists(id int64) error {
	var exists bool
	if err := d.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_schedules WHERE id=$1)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("schedule not found")
	}
	return nil
}
