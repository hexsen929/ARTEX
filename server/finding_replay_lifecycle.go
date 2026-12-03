package server

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"
)

// Retests and independent verification own their task operation until their
// real asynchronous conversation has stopped and its historical row is sealed.
// Terminal tasks may be checked manually, but deletion/archive always cancels
// the replay before the source can be removed.
func (s *Server) prepareFindingReplayTask(ctx context.Context, snapshotJSON json.RawMessage) (context.Context, func(), error) {
	var snapshot struct {
		Finding struct {
			TaskID int64 `json:"task_id"`
		} `json:"finding"`
	}
	if err := json.Unmarshal(snapshotJSON, &snapshot); err != nil {
		return ctx, func() {}, err
	}
	taskID := snapshot.Finding.TaskID
	if taskID <= 0 {
		return ctx, func() {}, nil
	}
	taskKey := strconv.FormatInt(taskID, 10)
	admitted := false
	if s.engine != nil {
		if !s.engine.beginTaskOperation(taskKey) {
			return ctx, func() {}, errors.New("source task is being removed or service is draining")
		}
		admitted = true
	}
	child, cancel := context.WithCancel(ctx)
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			cancel()
			if admitted {
				s.engine.decInflight(taskKey)
			}
		})
	}
	sourceAvailable := func() bool {
		if s.engine != nil && s.engine.IsDeleting(taskKey) {
			return false
		}
		var available bool
		err := s.m.pg.QueryRowContext(child, `SELECT EXISTS(SELECT 1 FROM tasks t WHERE t.id=$1 AND t.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM task_archives x WHERE x.task_id=t.id AND x.state!='archive_failed'))`, taskID).Scan(&available)
		return err == nil && available
	}
	if !sourceAvailable() {
		release()
		return ctx, func() {}, errors.New("source task was removed or archived before replay")
	}
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-ticker.C:
				if !sourceAvailable() {
					cancel()
					return
				}
			}
		}
	}()
	return child, release, nil
}
