package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

type calendarFixtureClock struct{ value atomic.Value }

func (c *calendarFixtureClock) Now() time.Time      { return c.value.Load().(time.Time) }
func (c *calendarFixtureClock) Set(value time.Time) { c.value.Store(value) }
func calendarTestFixture(t *testing.T) (*Server, *calendarFixtureClock) {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	t.Cleanup(restoreConcurrencySetting(t, m))
	if err = m.SetConcurrency(false, defaultConcurrencyLimit); err != nil {
		t.Fatal(err)
	}
	s := newAdmissionTestServer(m, nil)
	clock := &calendarFixtureClock{}
	clock.Set(calendarTestTime("2026-11-30T17:00:00+08:00"))
	s.calendarStartedAt = clock.Now()
	s.calendarNow = clock.Now
	return s, clock
}
func calendarFixtureTask(t *testing.T, s *Server) *Task {
	task, err := s.m.CreateTask("calendar task fixture", "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	task.updateLifecycle(func(state *taskLifecycleState) { state.FirstRunAt = 1 })
	t.Cleanup(func() { s.engine.StopTask(task.ID); _, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{}) })
	return task
}
func calendarFixturePlan(t *testing.T, s *Server, start, end string, arm bool, tasks ...*Task) *db.TaskSchedule {
	ids := []int64{}
	for _, task := range tasks {
		id, _ := strconv.ParseInt(task.ID, 10, 64)
		ids = append(ids, id)
	}
	item, err := s.m.pg.SaveTaskSchedule(context.Background(), 0, db.TaskScheduleInput{Name: "calendar integration fixture", Enabled: true, ScheduleType: "weekly", TimezoneMode: "beijing", Weekdays: []int{1, 2, 3, 4, 5}, StartTime: start, EndTime: end, TaskIDs: ids, ArmPaused: arm})
	if err != nil {
		t.Fatal(err)
	}
	// The evaluator uses the native persisted configuration time. The test clock
	// represents an earlier/later synthetic window, independent of the CI date.
	if _, err = s.m.pg.Exec(`UPDATE task_schedules SET created_at=$2,updated_at=$2 WHERE id=$1`, item.ID, s.calendarStartedAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	item, err = s.m.pg.GetTaskSchedule(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM task_schedules WHERE id=$1`, item.ID) })
	return item
}
func calendarFixtureTick(s *Server, now time.Time) {
	sc := newScheduler(s)
	sc.fireTaskSchedulesAt(now)
}
func TestCalendarNativePauseOwnershipManualOverrideAndWindowEnd(t *testing.T) {
	s, now := calendarTestFixture(t)
	task := calendarFixtureTask(t, s)
	manual := calendarFixtureTask(t, s)
	if err := s.m.SetTaskPaused(manual.ID, true); err != nil {
		t.Fatal(err)
	}
	s.engine.Pause(manual.ID, agent.AbortPausedByUser)
	calendarFixturePlan(t, s, "18:00", "23:00", false, task, manual)
	calendarFixtureTick(s, now.Now())
	if !task.lifecycleSnapshot().Paused {
		t.Fatal("calendar did not pause outside window")
	}
	now.Set(calendarTestTime("2026-11-30T18:00:05+08:00"))
	calendarFixtureTick(s, now.Now())
	if task.lifecycleSnapshot().Paused || !manual.lifecycleSnapshot().Paused {
		t.Fatal("calendar failed own resume or lifted a manual pause")
	}
	now.Set(calendarTestTime("2026-11-30T19:00:00+08:00"))
	if _, err := s.applyTaskControl(task, "pause"); err != nil {
		t.Fatal(err)
	}
	calendarFixtureTick(s, now.Now())
	if !task.lifecycleSnapshot().Paused {
		t.Fatal("explicit pause lifted")
	}
	now.Set(calendarTestTime("2026-11-30T22:30:00+08:00"))
	if _, err := s.applyTaskControl(task, "resume"); err != nil {
		t.Fatal(err)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	_, until, err := s.m.pg.CalendarTaskState(context.Background(), id)
	if err != nil || until == nil || !until.Equal(calendarTestTime("2026-11-30T23:00:00+08:00")) {
		t.Fatal("manual override deadline", until, err)
	}
	now.Set(calendarTestTime("2026-11-30T23:00:00+08:00"))
	calendarFixtureTick(s, now.Now())
	if !task.lifecycleSnapshot().Paused {
		t.Fatal("window end did not pause manual run")
	}
}
func TestCalendarQueueCannotPromoteAfterWindowCloses(t *testing.T) {
	s, now := calendarTestFixture(t)
	if err := s.m.SetConcurrency(true, 1); err != nil {
		t.Fatal(err)
	}
	holder := calendarFixtureTask(t, s)
	task := calendarFixtureTask(t, s)
	s.engine.started.Store(holder.ID, true)
	if err := s.m.SetTaskPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	s.engine.Pause(task.ID, calendarPauseCause)
	calendarFixturePlan(t, s, "18:00", "19:00", true, task)
	now.Set(calendarTestTime("2026-11-30T18:00:05+08:00"))
	calendarFixtureTick(s, now.Now())
	if !task.lifecycleSnapshot().Queued {
		t.Fatal("calendar bypassed native capacity")
	}
	if err := s.m.ApplyTaskPause(holder.ID); err != nil {
		t.Fatal(err)
	}
	now.Set(calendarTestTime("2026-11-30T19:00:00+08:00"))
	s.reconcileConcurrency()
	if !task.lifecycleSnapshot().Queued {
		t.Fatal("FIFO promoted after close before calendar tick")
	}
	calendarFixtureTick(s, now.Now())
	if !task.lifecycleSnapshot().Paused || task.lifecycleSnapshot().Queued {
		t.Fatal("calendar did not remove expired queued task")
	}
}
func TestCalendarUnionRestartMissedWindowAndTerminalProtection(t *testing.T) {
	s, now := calendarTestFixture(t)
	task := calendarFixtureTask(t, s)
	calendarFixturePlan(t, s, "18:00", "20:00", false, task)
	calendarFixturePlan(t, s, "19:00", "23:00", false, task)
	calendarFixtureTick(s, now.Now())
	now.Set(calendarTestTime("2026-11-30T18:00:05+08:00"))
	calendarFixtureTick(s, now.Now())
	now.Set(calendarTestTime("2026-11-30T20:00:00+08:00"))
	calendarFixtureTick(s, now.Now())
	if task.lifecycleSnapshot().Paused {
		t.Fatal("union closed while second window active")
	}
	if err := s.m.SetTaskStatus(task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	now.Set(calendarTestTime("2026-11-30T23:00:00+08:00"))
	calendarFixtureTick(s, now.Now())
	if task.lifecycleSnapshot().Status != "done" {
		t.Fatal("calendar revived terminal task")
	}
	fresh := calendarFixtureTask(t, s)
	if err := s.m.SetTaskPaused(fresh.ID, true); err != nil {
		t.Fatal(err)
	}
	item := calendarFixturePlan(t, s, "18:00", "23:00", true, fresh)
	now.Set(calendarTestTime("2026-11-30T18:30:05+08:00"))
	s.calendarStartedAt = calendarTestTime("2026-11-30T18:30:00+08:00")
	calendarFixtureTick(s, now.Now())
	if !fresh.lifecycleSnapshot().Paused {
		t.Fatal("restart replayed missed window")
	}
	item, err := s.m.pg.GetTaskSchedule(item.ID)
	if err != nil || item.LastWindowKey != "missed:active:2026-11-30T18:00" {
		t.Fatal(item, err)
	}
	if _, err = s.admitTask(fresh, "resume"); !errors.Is(err, errCalendarClosed) {
		t.Fatal("followup bypassed missed-window gate", err)
	}
}
func TestCalendarAPIAuthenticationVersionsAndRunThroughNativeAdmission(t *testing.T) {
	s, now := calendarTestFixture(t)
	s.jwtKey = []byte("synthetic-calendar-jwt-key-123456789")
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	task := calendarFixtureTask(t, s)
	if err = s.m.SetTaskPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	s.engine.Pause(task.ID, agent.AbortPausedByUser)
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	input := db.TaskScheduleInput{Name: "API calendar fixture", Enabled: true, TimezoneMode: "beijing", ScheduleType: "once", RunDate: "2026-11-30", StartTime: "18:00", EndTime: "23:00", TaskIDs: []int64{id}}
	if code, _ := pocRequest(t, s, "", http.MethodGet, "/api/schedules", nil); code != 401 {
		t.Fatal("anonymous calendar access")
	}
	code, out := pocRequest(t, s, token, http.MethodPost, "/api/schedules", input)
	if code != 201 {
		t.Fatal(code, out)
	}
	scheduleID := int64(out["id"].(float64))
	version := int64(out["version"].(float64))
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM task_schedules WHERE id=$1`, scheduleID) })
	path := fmt.Sprintf("/api/schedules/%d", scheduleID)
	code, out = pocRequest(t, s, token, http.MethodPost, path+"/run", map[string]any{"version": version})
	if code != 200 || task.lifecycleSnapshot().Paused {
		t.Fatal("manual run", code, out)
	}
	now.Set(calendarTestTime("2026-11-30T17:05:00+08:00"))
	calendarFixtureTick(s, now.Now())
	if task.lifecycleSnapshot().Paused {
		t.Fatal("manual release did not persist")
	}
	input.Version = version
	input.Enabled = false
	code, out = pocRequest(t, s, token, http.MethodPut, path, input)
	if code != 200 {
		t.Fatal(code, out)
	}
	if code, _ = pocRequest(t, s, token, http.MethodPut, path, input); code != 409 {
		t.Fatal("stale calendar overwrite", code)
	}
	code, out = pocRequest(t, s, token, http.MethodGet, path, nil)
	if code != 200 || len(out["history"].([]any)) == 0 {
		t.Fatal("history absent", code, out)
	}
	latest := int64(out["version"].(float64))
	code, out = pocRequest(t, s, token, http.MethodDelete, fmt.Sprintf("%s?version=%d", path, latest), nil)
	if code != 200 {
		t.Fatal(code, out)
	}
}

func TestCalendarRepeatedManualPauseRevokesAutomaticResume(t *testing.T) {
	s, clock := calendarTestFixture(t)
	task := calendarFixtureTask(t, s)
	calendarFixturePlan(t, s, "18:00", "23:00", false, task)
	calendarFixtureTick(s, clock.Now())
	if !task.lifecycleSnapshot().Paused {
		t.Fatal("task not calendar-paused")
	}
	if _, err := s.applyTaskControl(task, "pause"); err == nil {
		t.Fatal("native already-paused response changed")
	}
	clock.Set(calendarTestTime("2026-11-30T18:00:05+08:00"))
	calendarFixtureTick(s, clock.Now())
	if !task.lifecycleSnapshot().Paused {
		t.Fatal("calendar lifted an explicit repeated pause")
	}
}
