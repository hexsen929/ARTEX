package server

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/hexsen929/openai/db"
)

const (
	p0PriorityFloor = 8
	p0ClaimTimeout  = 5 * time.Minute
	p0WatchInterval = time.Minute
)

func p0ClaimOverdue(priority, topPriority int, createdAt, now time.Time) (bool, time.Duration) {
	if priority < p0PriorityFloor || priority < topPriority {
		return false, 0
	}
	waited := now.Sub(createdAt)
	return waited >= p0ClaimTimeout, waited
}

func (e *Engine) p0MarkReported(taskID string, intentID int64) bool {
	value, _ := e.p0Reported.LoadOrStore(taskID, &sync.Map{})
	_, loaded := value.(*sync.Map).LoadOrStore(intentID, true)
	return !loaded
}

func (e *Engine) p0Unmark(taskID string, intentID int64) {
	if value, ok := e.p0Reported.Load(taskID); ok {
		value.(*sync.Map).Delete(intentID)
	}
}

// reportOverdueP0Intents adds one scheduler hint when the highest-priority open
// intent has waited at least five minutes. The check runs in Go and only reads
// and writes the exploration store; it does not consume an LLM call.
func (e *Engine) reportOverdueP0Intents(t *Task) {
	if t == nil || t.Store == nil || e.IsPaused(t.ID) || e.IsDeleting(t.ID) || e.isSettling(t.ID) {
		return
	}
	if e.m != nil && isTerminalStatus(e.m.TaskStatus(t.ID)) {
		return
	}
	if _, worker := e.snapshotFor(t); worker == nil {
		return
	}
	frontier, err := t.Store.Frontier(50)
	if err != nil {
		log.Printf("[scheduler] task %s priority-intent watch failed: %v", t.ID, err)
		return
	}
	topPriority := 0
	for _, intent := range frontier {
		if intent.Priority > topPriority {
			topPriority = intent.Priority
		}
	}
	now := time.Now()
	for _, intent := range frontier {
		overdue, waited := p0ClaimOverdue(intent.Priority, topPriority, intent.CreatedAt, now)
		if !overdue || !e.p0MarkReported(t.ID, intent.ID) {
			continue
		}
		message := fmt.Sprintf("【调度】高优先级意图 #%d 已等待 %d 分钟仍未领取，请检查任务调度。", intent.ID, int(waited.Minutes()))
		_, err := t.Store.AddNode(db.KindHint, map[string]any{
			"text": message, "kind": "p0_unclaimed", "intent_id": intent.ID,
		}, 0, "active", "scheduler", nil)
		if err != nil {
			e.p0Unmark(t.ID, intent.ID)
			log.Printf("[scheduler] task %s could not record overdue intent #%d: %v", t.ID, intent.ID, err)
			continue
		}
		log.Printf("[scheduler] task %s priority intent #%d waited %s without a claim", t.ID, intent.ID, waited.Round(time.Second))
	}
}
