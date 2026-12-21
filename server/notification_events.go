package server

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hexsen929/openai/notify"
)

// lifecycleNotificationItem renders only durable identifiers and aggregate
// counts. Never add task descriptions, goal payloads or proof bodies here:
// channels are third-party destinations and task material can contain secrets.
func lifecycleNotificationItem(snap notify.Snapshot, baseURL string) (notify.Item, error) {
	if snap.TaskID <= 0 {
		return notify.Item{}, fmt.Errorf("lifecycle notification has no task reference")
	}
	it := notify.Item{Kind: snap.Kind, TaskID: snap.TaskID, GoalID: snap.GoalID,
		TaskStatus: snap.TaskStatus, EvidenceIDs: append([]int64{}, snap.EvidenceIDs...)}
	switch snap.Kind {
	case notify.EventTaskCompleted:
		switch snap.TaskStatus {
		case "done", "failed", "timeout":
		default:
			return notify.Item{}, fmt.Errorf("task notification is not terminal")
		}
		it.Name = fmt.Sprintf("Task #%d finished", snap.TaskID)
		it.Summary = fmt.Sprintf("Status: %s; goals achieved: %d/%d; findings recorded: %d.",
			snap.TaskStatus, snap.GoalsMet, snap.GoalsTotal, snap.FindingsTotal)
	case notify.EventGoalMet:
		if snap.GoalID <= 0 || len(snap.EvidenceIDs) == 0 || len(snap.EvidenceIDs) > 16 {
			return notify.Item{}, fmt.Errorf("goal notification has no bounded proof reference")
		}
		proofs := make([]string, 0, len(snap.EvidenceIDs))
		for _, id := range snap.EvidenceIDs {
			if id <= 0 {
				return notify.Item{}, fmt.Errorf("goal notification has an invalid proof reference")
			}
			proofs = append(proofs, "#"+strconv.FormatInt(id, 10))
		}
		it.Name = fmt.Sprintf("Task #%d: goal #%d achieved", snap.TaskID, snap.GoalID)
		it.Summary = fmt.Sprintf("Goal progress: %d/%d achieved. Recorded proof nodes: %s.", snap.GoalsMet, snap.GoalsTotal, strings.Join(proofs, ", "))
	default:
		return notify.Item{}, fmt.Errorf("unsupported lifecycle notification kind")
	}
	if baseURL != "" {
		it.DetailURL = fmt.Sprintf("%s/function/tasks/detail?id=%d", strings.TrimRight(baseURL, "/"), snap.TaskID)
	}
	return it, nil
}
