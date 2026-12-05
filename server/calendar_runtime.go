package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

var calendarPauseCause = agent.Causef("paused_by_calendar", "task paused outside its calendar window", "the calendar window is closed; only a calendar-owned pause may be resumed automatically")
var errCalendarClosed = errors.New("task calendar window is closed")

func (s *Server) calendarTime() time.Time {
	if s.calendarNow != nil {
		return s.calendarNow()
	}
	return time.Now()
}
func (s *Server) calendarBoot() time.Time {
	if !s.calendarStartedAt.IsZero() {
		return s.calendarStartedAt
	}
	return s.calendarTime()
}

// calendarAdmission runs inside native concMu. An explicit human resume can
// override a closed window until the earliest configured next end. Automated
// follow-ups and FIFO promotion never acquire that override.
func (s *Server) calendarAdmission(t *Task, manual bool) (*time.Time, error) {
	if s.m == nil || s.m.pg == nil {
		return nil, nil
	}
	id, err := strconv.ParseInt(t.ID, 10, 64)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctxOrBackground()), 2*time.Second)
	defer cancel()
	items, err := s.m.pg.CalendarSchedules(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("calendar configuration unavailable")
	}
	if len(items) == 0 {
		return nil, nil
	}
	attached, open := false, false
	now := s.calendarTime()
	var until *time.Time
	for _, item := range items {
		if !item.Enabled {
			continue
		}
		attached = true
		window := evaluateRuntimeScheduleWindow(item, now, s.calendarBoot())
		open = open || window.active
		ordinary := evaluateScheduleWindow(item, now)
		if ordinary.nextEnd != nil && ordinary.nextEnd.After(now) && (until == nil || ordinary.nextEnd.Before(*until)) {
			end := *ordinary.nextEnd
			until = &end
		}
	}
	if !attached {
		return nil, nil
	}
	if manual {
		if until == nil {
			end := time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
			until = &end
		}
		return until, nil
	}
	_, manualUntil, err := s.m.pg.CalendarTaskState(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("task calendar state unavailable")
	}
	if manualUntil != nil && manualUntil.After(now) {
		open = true
	}
	if !open {
		return nil, errCalendarClosed
	}
	return nil, nil
}
func (s *Server) ctxOrBackground() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

func (sc *Scheduler) fireTaskSchedulesAt(now time.Time) {
	sc.s.calendarMu.Lock()
	defer sc.s.calendarMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(sc.s.ctxOrBackground()), 5*time.Second)
	defer cancel()
	items, err := sc.pg.CalendarSchedules(ctx, 0)
	if err != nil {
		log.Printf("[calendar] schedule read failed")
		return
	}
	open := map[int64]bool{}
	managedPlans := map[int64]*db.TaskSchedule{}
	windows := map[int64]scheduleWindow{}
	for _, item := range items {
		window := evaluateRuntimeScheduleWindow(item, now, sc.startedAt)
		windows[item.ID] = window
		if !item.Enabled {
			continue
		}
		for _, id := range item.TaskIDs {
			if !open[id] {
				managedPlans[id] = item
			}
			if window.active {
				open[id] = true
				managedPlans[id] = item
			}
		}
	}
	ids := make([]int64, 0, len(managedPlans))
	for id := range managedPlans {
		ids = append(ids, id)
	}
	// Deterministic IDs preserve FIFO admission ordering for the same window.
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		item := managedPlans[id]
		task, ok := sc.s.m.Task(strconv.FormatInt(id, 10))
		if !ok {
			continue
		}
		state := task.lifecycleSnapshot()
		if db.IsTerminal(state.Status) {
			continue
		}
		managed, manualUntil, err := sc.pg.CalendarTaskState(ctx, id)
		if err != nil {
			continue
		}
		allowed := open[id] || manualUntil != nil && manualUntil.After(now)
		action := ""
		if !allowed && !state.Paused {
			action = "pause"
		}
		if allowed && state.Paused && managed {
			action = "resume"
		}
		if action == "" {
			continue
		}
		var result taskControlResult
		if action == "resume" {
			queued, admitErr := sc.s.admitTaskWhen(task, "resume", true, true)
			err = admitErr
			result.Queued = queued
		} else {
			result, err = sc.s.applyTaskControlWithCause(task, "pause", calendarPauseCause)
		}
		message := "calendar window transition"
		if result.Queued {
			message = "admitted to native FIFO queue"
		}
		if err != nil {
			message = "native task admission or lifecycle changed"
		}
		_ = sc.pg.RecordScheduleHistory(item.ID, id, action, err == nil, message)
	}
	for _, item := range items {
		window := windows[item.ID]
		status := "outside"
		if !item.Enabled {
			status = "paused"
		} else if window.active {
			status = "running"
		} else if window.complete {
			status = "completed"
		} else if item.LastWindowKey == "" {
			status = "waiting"
		}
		key := item.LastWindowKey
		if window.active {
			key = window.key
		} else if strings.HasPrefix(window.key, "missed:") {
			key = window.key
		}
		if status == item.Status && key == item.LastWindowKey {
			continue
		}
		if err := sc.pg.TouchTaskSchedule(ctx, item, status, key, ""); err != nil {
			continue
		}
		_ = sc.pg.RecordScheduleHistory(item.ID, 0, status, true, "calendar window state")
	}
}
