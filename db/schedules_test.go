package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func calendarDB(t *testing.T) (*DB, *Task) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	task, err := d.CreateTask("calendar fixture", "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	return d, task
}
func calendarInput(taskID int64) TaskScheduleInput {
	return TaskScheduleInput{Name: "calendar fixture", Enabled: true, ScheduleType: "weekly", TimezoneMode: "beijing", Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "18:00", EndTime: "23:00", TaskIDs: []int64{taskID}}
}
func TestCalendarInputRejectsInvalidDateTimeAndBindings(t *testing.T) {
	valid := calendarInput(1)
	for _, edit := range []func(*TaskScheduleInput){func(i *TaskScheduleInput) { i.Name = "" }, func(i *TaskScheduleInput) { i.StartTime = "24:00" }, func(i *TaskScheduleInput) { i.EndTime = "25:00" }, func(i *TaskScheduleInput) { i.TaskIDs = []int64{1, 1} }, func(i *TaskScheduleInput) { i.TaskIDs = nil }, func(i *TaskScheduleInput) { i.Weekdays = []int{1, 1} }, func(i *TaskScheduleInput) { i.Weekdays = []int{8} }, func(i *TaskScheduleInput) { i.TimezoneMode = "unknown" }, func(i *TaskScheduleInput) { i.ScheduleType = "once"; i.RunDate = "2026-02-30" }, func(i *TaskScheduleInput) {
		i.ScheduleType = "once"
		i.RunDate = "2026-11-30"
		i.EndDate = "2026-11-29"
	}, func(i *TaskScheduleInput) {
		i.ScheduleType = "once"
		i.RunDate = "2026-11-30"
		i.EndDate = i.RunDate
		i.EndTime = "17:00"
	}} {
		in := valid
		edit(&in)
		if err := ValidateTaskScheduleInput(in); !errors.Is(err, ErrScheduleInput) {
			t.Fatal("invalid schedule accepted", in, err)
		}
	}
	valid.EndTime = "24:00"
	if err := ValidateTaskScheduleInput(valid); err != nil {
		t.Fatal("24:00 end rejected", err)
	}
}
func TestCalendarStoreVersionArmingAndAtomicBindings(t *testing.T) {
	d, task := calendarDB(t)
	ctx := context.Background()
	if err := d.SetPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	in := calendarInput(task.ID)
	in.ArmPaused = true
	item, err := d.SaveTaskSchedule(ctx, 0, in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM task_schedules WHERE id=$1`, item.ID) })
	managed, _, err := d.CalendarTaskState(ctx, task.ID)
	if err != nil || !managed {
		t.Fatal("explicit arming not recorded", err)
	}
	old := item.Version
	in.Version = old
	in.Name = "changed fixture"
	in.ArmPaused = false
	item, err = d.SaveTaskSchedule(ctx, item.ID, in)
	if err != nil || item.Version != old+1 {
		t.Fatal(item, err)
	}
	if _, err = d.SaveTaskSchedule(ctx, item.ID, in); !errors.Is(err, ErrScheduleConflict) {
		t.Fatal("stale schedule overwrote config", err)
	}
	if err = d.DeleteTaskSchedule(ctx, item.ID, old); !errors.Is(err, ErrScheduleConflict) {
		t.Fatal("stale delete", err)
	}
	d.SetMaxOpenConns(1)
	listed, err := d.CalendarSchedules(ctx, task.ID)
	d.SetMaxOpenConns(10)
	if err != nil || len(listed) != 1 || len(listed[0].TaskIDs) != 1 {
		t.Fatal("single connection list", listed, err)
	}
	in.Version = item.Version
	in.TaskIDs = append(in.TaskIDs, 999999999)
	if _, err = d.SaveTaskSchedule(ctx, item.ID, in); err == nil {
		t.Fatal("unknown binding accepted")
	}
	stored, err := d.GetTaskSchedule(item.ID)
	if err != nil || stored.Version != item.Version || stored.Name != item.Name {
		t.Fatal("failed mutation changed schedule", stored, err)
	}
	if err = d.RecordScheduleHistory(item.ID, task.ID, "fixture", true, "synthetic"); err != nil {
		t.Fatal(err)
	}
	history, err := d.ListScheduleHistory(item.ID)
	if err != nil || len(history) < 2 {
		t.Fatal(history, err)
	}
	if err = d.DeleteTaskSchedule(ctx, item.ID, item.Version); err != nil {
		t.Fatal(err)
	}
	history, err = d.ListScheduleHistory(item.ID)
	if err != nil || len(history) != 0 {
		t.Fatal("history not cascaded", history, err)
	}
}
func TestCalendarCannotBindArchivedOrDeletedTask(t *testing.T) {
	d, task := calendarDB(t)
	if _, err := d.Exec(`UPDATE tasks SET archived_at=$2 WHERE id=$1`, task.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveTaskSchedule(t.Context(), 0, calendarInput(task.ID)); err == nil {
		t.Fatal("archived task bound")
	}
	if _, err := d.Exec(`UPDATE tasks SET archived_at=NULL WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteTask(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SaveTaskSchedule(t.Context(), 0, calendarInput(task.ID)); err == nil {
		t.Fatal("deleted task bound")
	}
	var count int
	if err := d.QueryRow(`SELECT count(*) FROM task_schedules WHERE name=$1`, fmt.Sprintf("unused-%d", task.ID)).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestCalendarEnabledEditRevokesPreviousManualRelease(t *testing.T) {
	d, task := calendarDB(t)
	input := calendarInput(task.ID)
	item, err := d.SaveTaskSchedule(t.Context(), 0, input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM task_schedules WHERE id=$1`, item.ID) })
	if _, err = d.Exec(`UPDATE tasks SET calendar_manual_until='9999-12-31'::timestamptz WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	input.Version = item.Version
	input.EndTime = "20:00"
	if _, err = d.SaveTaskSchedule(t.Context(), item.ID, input); err != nil {
		t.Fatal(err)
	}
	_, until, err := d.CalendarTaskState(t.Context(), task.ID)
	if err != nil || until != nil {
		t.Fatal("old manual release survived the new enabled calendar", until, err)
	}
}
