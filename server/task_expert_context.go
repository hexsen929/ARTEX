package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
)

// Only a server-created task association supplies task tools. A task ID in a
// prompt, a title, or tool input never selects or grants an exploration store.
func (s *Server) taskExpertTask(ctx context.Context, c *db.Conversation) (*Task, error) {
	var taskID int64
	var key string
	err := s.m.pg.QueryRowContext(ctx, `SELECT task_id,agent_key FROM task_expert_conversations WHERE conversation_id=$1`, c.ID).Scan(&taskID, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if key != c.AgentKey {
		return nil, errors.New("expert conversation role binding changed")
	}
	var available bool
	err = s.m.pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks t JOIN agents a ON a.key=$2
 WHERE t.id=$1 AND a.enabled AND t.deleted_at IS NULL AND NOT t.paused
 AND t.status NOT IN ('done','failed','timeout')
 AND NOT EXISTS(SELECT 1 FROM task_archives x WHERE x.task_id=t.id AND x.state!='archive_failed'))`, taskID, key).Scan(&available)
	if err != nil {
		return nil, err
	}
	if !available {
		return nil, errors.New("source task is paused, archived, terminal or removed, or the expert role is disabled")
	}
	id := strconv.FormatInt(taskID, 10)
	task, ok := s.m.Task(id)
	if !ok || task.Store == nil || s.engine != nil && s.engine.IsDeleting(id) {
		return nil, errors.New("source task is unavailable")
	}
	lifecycle := task.lifecycleSnapshot()
	if lifecycle.Paused || isTerminalStatus(lifecycle.Status) {
		return nil, errors.New("source task is paused or terminal")
	}
	return task, nil
}

func (s *Server) prepareTaskExpertTurn(ctx context.Context, c *db.Conversation) (context.Context, func(), error) {
	// Independent checks own a dedicated immutable evidence context and may
	// verify an old finding after its source task is complete, like retests.
	if c.AgentKey == db.FindingVerifierAgentKey || c.AgentKey == db.FindingRetestAgentKey {
		return ctx, func() {}, nil
	}
	task, err := s.taskExpertTask(ctx, c)
	if err != nil || task == nil {
		return ctx, func() {}, err
	}
	if s.engine != nil && !s.engine.beginTaskOperation(task.ID) {
		return ctx, func() {}, errors.New("source task is being removed")
	}
	child, cancel := context.WithCancel(ctx)
	cleanup := func() {
		cancel()
		if s.engine != nil {
			s.engine.decInflight(task.ID)
		}
	}
	constraints, err := task.Store.ListConstraints()
	if err != nil {
		cleanup()
		return ctx, func() {}, fmt.Errorf("read source task constraints: %w", err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	address, certificate, err := s.m.TaskProxyForTaskChecked(child, taskID)
	if err != nil {
		cleanup()
		return ctx, func() {}, err
	}
	tsx := agent.NewToolSet(task.Store, c.AgentKey)
	tsx.SetTaskID(taskID)
	tsx.SetWorkBase(s.m.dir)
	tsx.SetFindingRecorder(s.evidenceStore())
	tsx.SetNotify(task.Notify)
	tsx.SetNotifyFinding(task.NotifyFinding)
	tsx.SetNotifyHint(task.NotifyHint)
	tsx.SetCoverageEnabled(task.CoverageEnabled)
	if s.m.assets != nil {
		tsx.SetAssetStore(s.m.assets, s.m.assets.Companies())
	}
	if s.m.enrich != nil {
		tsx.SetEnrich(s.m.enrich)
	}
	if s.engine != nil {
		if sg := s.engine.statefulGuardForTask(); sg != nil {
			child = intercept.WithStatefulGuard(child, sg)
			tsx.SetStatefulGuard(sg)
		}
	}
	child = agent.WithRunInfo(child, agent.RunInfo{TaskID: taskID, ExplorationID: task.ExpID})
	child = intercept.WithTaskContext(child, task.ID, c.AgentKey, nil)
	child = agent.WithTaskChatTools(child, tsx.DropCoverageTools(tsx.AllDomainTools()))
	child = agent.WithTaskChatConstraints(child, constraints)
	child = agent.WithTaskChatProxy(child, address, certificate)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-ticker.C:
				if _, err := s.taskExpertTask(child, c); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	return child, cleanup, nil
}

// A trigger's concrete task is persisted before any agent turn is started.
// Merged fires from several tasks carry taskID=0 and retain cross-task tools.
func (s *Server) linkTriggeredTaskConversation(ctx context.Context, c *db.Conversation, taskID int64) error {
	if taskID <= 0 {
		return nil
	}
	result, err := s.m.pg.ExecContext(ctx, `INSERT INTO task_expert_conversations(conversation_id,task_id,agent_key)
 SELECT $1,id,$3 FROM tasks WHERE id=$2 AND deleted_at IS NULL
 ON CONFLICT(conversation_id) DO NOTHING`, c.ID, taskID, c.AgentKey)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("source task was removed before the expert conversation could be linked")
	}
	return nil
}

// validateTaskExpertTargetScope permits conversation-owned target approvals
// only for the exact persisted task/role association of this running chat.
// It never copies task pins into the conversation or relaxes an unlinked chat.
func (s *Server) validateTaskExpertTargetScope(ctx context.Context, taskID, conversationID int64) error {
	if taskID <= 0 || conversationID <= 0 || intercept.ConvIDFromContext(ctx) != conversationID || agent.RunInfoFrom(ctx).TaskID != taskID {
		return errors.New("expert target approval scope does not match the running conversation")
	}
	var c db.Conversation
	err := s.m.pg.QueryRowContext(ctx, `SELECT c.id,c.agent_key FROM conversations c JOIN task_expert_conversations x ON x.conversation_id=c.id AND x.agent_key=c.agent_key WHERE c.id=$1 AND x.task_id=$2`, conversationID, taskID).Scan(&c.ID, &c.AgentKey)
	if err != nil {
		return errors.New("conversation is not explicitly bound to this task")
	}
	task, err := s.taskExpertTask(ctx, &c)
	if err != nil {
		return err
	}
	if task == nil {
		return errors.New("expert source task is unavailable")
	}
	return nil
}
