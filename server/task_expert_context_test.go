package server

import (
	"strconv"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/intercept"
)

func TestTaskExpertRequiresExactLivePersistedAssociation(t *testing.T) {
	s, _, _ := pocTestServer(t)
	task, err := s.m.CreateTask("synthetic expert context", "fixture goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(taskID) })
	conv, err := s.m.pg.CreateConversationGated("worker", "fixture expert", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.DeleteConversation(conv.ID) })
	ctx := agent.WithRunInfo(intercept.WithConvID(t.Context(), conv.ID), agent.RunInfo{TaskID: taskID})
	if err := s.validateTaskExpertTargetScope(ctx, taskID, conv.ID); err == nil {
		t.Fatal("unlinked conversation inherited task approval")
	}
	if err := s.linkTriggeredTaskConversation(t.Context(), conv, taskID); err != nil {
		t.Fatal(err)
	}
	if err := s.validateTaskExpertTargetScope(ctx, taskID, conv.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.validateTaskExpertTargetScope(ctx, taskID+1, conv.ID); err == nil {
		t.Fatal("different task accepted")
	}
	if err := s.validateTaskExpertTargetScope(ctx, taskID, conv.ID+1); err == nil {
		t.Fatal("different conversation accepted")
	}
	if _, err := s.m.pg.Exec(`UPDATE conversations SET agent_key='planner' WHERE id=$1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.validateTaskExpertTargetScope(ctx, taskID, conv.ID); err == nil {
		t.Fatal("changed role retained task approvals")
	}
	if _, err := s.m.pg.Exec(`UPDATE conversations SET agent_key='worker' WHERE id=$1`, conv.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.m.pg.SetPaused(taskID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.validateTaskExpertTargetScope(ctx, taskID, conv.ID); err == nil {
		t.Fatal("paused task retained expert execution")
	}
}
