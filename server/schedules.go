package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/hexsen929/openai/db"
)

func (s *Server) registerCalendarRoutes(mux *http.ServeMux) {
	add := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.pg(w) != nil {
				handler(w, r)
			}
		})
	}
	add("GET /api/schedules", s.listSchedules)
	add("POST /api/schedules", s.createSchedule)
	add("GET /api/schedules/{id}", s.getSchedule)
	add("PUT /api/schedules/{id}", s.updateSchedule)
	add("DELETE /api/schedules/{id}", s.deleteSchedule)
	add("POST /api/schedules/{id}/enabled", s.setScheduleEnabled)
	add("POST /api/schedules/{id}/run", s.runScheduleNow)
}
func scheduleDecode(w http.ResponseWriter, r *http.Request, out any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "Invalid or oversized calendar JSON object")
		return false
	}
	return true
}
func calendarError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrScheduleInput):
		writeErr(w, 400, err.Error())
	case errors.Is(err, db.ErrScheduleConflict):
		writeErr(w, 409, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, 404, "Calendar or live task not found")
	default:
		log.Printf("[calendar] storage operation failed")
		writeErr(w, 503, "Calendar operation failed; reload to check state")
	}
}
func calendarID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "Invalid calendar ID")
		return 0, false
	}
	return id, true
}
func (s *Server) scheduleDTO(item *db.TaskSchedule) map[string]any {
	raw, _ := json.Marshal(item)
	dto := map[string]any{}
	_ = json.Unmarshal(raw, &dto)
	window := evaluateRuntimeScheduleWindow(item, s.calendarTime(), s.calendarBoot())
	dto["timezone"] = scheduleLocation(item.TimezoneMode).String()
	dto["server_time"] = s.calendarTime()
	if item.Enabled && item.Status != "completed" {
		dto["next_start"] = window.nextStart
		dto["next_end"] = window.nextEnd
	}
	return dto
}
func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) {
	items, err := s.m.pg.CalendarSchedules(r.Context(), 0)
	if err != nil {
		calendarError(w, err)
		return
	}
	out := []map[string]any{}
	for _, item := range items {
		out = append(out, s.scheduleDTO(item))
	}
	writeJSON(w, 200, map[string]any{"schedules": out})
}
func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	id, ok := calendarID(w, r)
	if !ok {
		return
	}
	item, err := s.m.pg.GetTaskSchedule(id)
	if err != nil {
		calendarError(w, err)
		return
	}
	history, err := s.m.pg.ListScheduleHistory(id)
	if err != nil {
		calendarError(w, err)
		return
	}
	out := s.scheduleDTO(item)
	out["history"] = history
	writeJSON(w, 200, out)
}
func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	var in db.TaskScheduleInput
	if !scheduleDecode(w, r, &in) {
		return
	}
	s.calendarMu.Lock()
	item, err := s.m.pg.SaveTaskSchedule(r.Context(), 0, in)
	s.calendarMu.Unlock()
	if err != nil {
		calendarError(w, err)
		return
	}
	out := s.scheduleDTO(item)
	if in.Enabled && in.StartImmediately {
		out["manual_results"] = s.startScheduleTasksNow(item)
	}
	writeJSON(w, 201, out)
}
func (s *Server) updateSchedule(w http.ResponseWriter, r *http.Request) {
	id, ok := calendarID(w, r)
	if !ok {
		return
	}
	var in db.TaskScheduleInput
	if !scheduleDecode(w, r, &in) {
		return
	}
	s.calendarMu.Lock()
	item, err := s.m.pg.SaveTaskSchedule(r.Context(), id, in)
	s.calendarMu.Unlock()
	if err != nil {
		calendarError(w, err)
		return
	}
	writeJSON(w, 200, s.scheduleDTO(item))
}
func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, ok := calendarID(w, r)
	if !ok {
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil || version <= 0 {
		calendarError(w, db.ErrScheduleInput)
		return
	}
	s.calendarMu.Lock()
	err = s.m.pg.DeleteTaskSchedule(r.Context(), id, version)
	s.calendarMu.Unlock()
	if err != nil {
		calendarError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}
func scheduleInputFrom(item *db.TaskSchedule) db.TaskScheduleInput {
	return db.TaskScheduleInput{Version: item.Version, Name: item.Name, Remark: item.Remark, Enabled: item.Enabled, TimezoneMode: item.TimezoneMode, ScheduleType: item.ScheduleType, RunDate: item.RunDate, EndDate: item.EndDate, Weekdays: item.Weekdays, StartTime: item.StartTime[:5], EndTime: calendarInputClock(item.EndTime), StartImmediately: item.StartImmediately, TaskIDs: item.TaskIDs}
}
func calendarInputClock(clock string) string {
	if len(clock) > 5 {
		return clock[:5]
	}
	return clock
}
func (s *Server) setScheduleEnabled(w http.ResponseWriter, r *http.Request) {
	id, ok := calendarID(w, r)
	if !ok {
		return
	}
	var req struct {
		Version int64 `json:"version"`
		Enabled bool  `json:"enabled"`
	}
	if !scheduleDecode(w, r, &req) {
		return
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	item, err := s.m.pg.GetTaskSchedule(id)
	if err != nil {
		calendarError(w, err)
		return
	}
	if item.Version != req.Version {
		calendarError(w, db.ErrScheduleConflict)
		return
	}
	in := scheduleInputFrom(item)
	in.Enabled = req.Enabled
	in.StartImmediately = false
	saved, err := s.m.pg.SaveTaskSchedule(r.Context(), id, in)
	if err != nil {
		calendarError(w, err)
		return
	}
	writeJSON(w, 200, s.scheduleDTO(saved))
}
func (s *Server) startScheduleTasksNow(item *db.TaskSchedule) []map[string]any {
	results := []map[string]any{}
	for _, id := range item.TaskIDs {
		result := map[string]any{"task_id": id, "ok": false}
		task, exists := s.m.Task(strconv.FormatInt(id, 10))
		message := "live task not found"
		if exists {
			state := task.lifecycleSnapshot()
			if db.IsTerminal(state.Status) {
				message = "terminal tasks are not restarted by calendars"
			} else if !state.Paused {
				queued, err := s.admitTaskWhen(task, "resume", false, false, true)
				result["ok"] = err == nil
				result["queued"] = queued
				message = "manual run preserved current native admission"
				if err != nil {
					message = "native admission failed"
				}
			} else {
				control, err := s.applyTaskControl(task, "resume")
				if err == nil {
					result["ok"] = true
					result["queued"] = control.Queued
					message = "manual calendar run through native admission"
				} else {
					message = "native admission failed"
				}
			}
		}
		result["message"] = message
		_ = s.m.pg.RecordScheduleHistory(item.ID, id, "manual_run", result["ok"].(bool), message)
		results = append(results, result)
	}
	return results
}
func (s *Server) runScheduleNow(w http.ResponseWriter, r *http.Request) {
	id, ok := calendarID(w, r)
	if !ok {
		return
	}
	var req struct {
		Version int64 `json:"version"`
	}
	if !scheduleDecode(w, r, &req) {
		return
	}
	s.calendarMu.Lock()
	defer s.calendarMu.Unlock()
	item, err := s.m.pg.GetTaskSchedule(id)
	if err != nil {
		calendarError(w, err)
		return
	}
	if item.Version != req.Version {
		calendarError(w, db.ErrScheduleConflict)
		return
	}
	writeJSON(w, 200, map[string]any{"results": s.startScheduleTasksNow(item)})
}

// A test and startup helper can evaluate a fixed tick without adding a second
// scheduler goroutine; production calls it from Scheduler.Run before FIFO promotion.
func (s *Server) calendarTick(ctx context.Context, now time.Time) {
	if ctx.Err() != nil {
		return
	}
	sc := newScheduler(s)
	sc.fireTaskSchedulesAt(now)
}
