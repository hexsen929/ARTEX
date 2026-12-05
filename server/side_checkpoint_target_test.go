package server

import (
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Autumn-27/norma/transcript"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

// A conversation can carry a task's execution/target attribution without being
// a task-owned side-question session. Exercise the actual Chat capture hooks,
// background persistence queue and database constraint together.
func TestSideTaskAttributedConversationCheckpointPersists(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming_%t", streaming), func(t *testing.T) {
			f := newSideHTTPFixture(t)
			close(f.provider.release)
			parent, _ := f.conversation(t)
			task, err := f.m.CreateTask("checkpoint target fixture", "synthetic task attribution", nil, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			taskID, err := strconv.ParseInt(task.ID, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.m.pg.DeleteTask(taskID) })
			intentID, err := task.Store.AddNode(db.KindIntent, map[string]any{"summary": "synthetic attribution"}, 1, "paused", "planner", nil)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			chat := agent.NewChatAgent(f.s.llmDirect, "fixture", dir, transcript.NewStore(filepath.Join(dir, "transcripts")), 100000)
			chat.SetNonStreaming(func() bool { return !streaming })
			ctx := agent.WithRunInfo(f.s.ctx, agent.RunInfo{TaskID: taskID, ExplorationID: task.ExpID, IntentID: intentID})
			if _, err = chat.Chat(ctx, "mainagent", fmt.Sprintf("conv-%d", parent.ConversationID), "checkpoint fixture", 2, time.Minute, false, func(db.Activity) {}); err != nil {
				t.Fatal(err)
			}
			f.s.flushSideSnapshots()
			f.s.side.mu.Lock()
			_, pending := f.s.side.pending[parent.Key()]
			_, latest := f.s.side.latest[parent.Key()]
			f.s.side.mu.Unlock()
			if pending || latest {
				t.Fatalf("conversation checkpoint remains in retry queue: pending=%t latest=%t", pending, latest)
			}
			saved, err := f.m.pg.SideSnapshot(t.Context(), parent.Key())
			if err != nil || saved == nil || saved.Parent != parent {
				t.Fatalf("conversation checkpoint was not persisted under its exclusive parent: %+v %v", saved, err)
			}
			var exclusive bool
			if err = f.m.pg.QueryRow(`SELECT conversation_id=$2 AND task_id IS NULL AND exploration_id IS NULL AND intent_id IS NULL FROM side_question_sessions WHERE session_key=$1`, parent.Key(), parent.ConversationID).Scan(&exclusive); err != nil || !exclusive {
				t.Fatalf("stored parent violates conversation ownership: %t %v", exclusive, err)
			}
			// Removing the target task must not remove the independent chat's
			// checkpoint; deleting the actual conversation must cascade it.
			if err = f.m.pg.DeleteTask(taskID); err != nil {
				t.Fatal(err)
			}
			if saved, err = f.m.pg.SideSnapshot(t.Context(), parent.Key()); err != nil || saved == nil {
				t.Fatalf("task deletion removed independent conversation checkpoint: %+v %v", saved, err)
			}
			if err = f.m.pg.DeleteConversation(parent.ConversationID); err != nil {
				t.Fatal(err)
			}
			if saved, err = f.m.pg.SideSnapshot(t.Context(), parent.Key()); err != nil || saved != nil {
				t.Fatalf("conversation deletion left checkpoint: %+v %v", saved, err)
			}
		})
	}
}
