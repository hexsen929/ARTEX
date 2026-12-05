package server

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/guard"
	"github.com/hexsen929/openai/intercept"
	"github.com/hexsen929/openai/session"
)

const sessionTargetWait = intercept.DefaultTargetWaitBound

// Resolve the current task rather than treating a resource id or a missing
// hook scope as an implicit target exemption. Existing conversation scopes are
// retained for explicitly bound taskless remote chats.
func (s *Server) sessionTargetContext(ctx context.Context, taskID int64, wait time.Duration) (context.Context, error) {
	if taskID <= 0 {
		return ctx, nil
	}
	id := strconv.FormatInt(taskID, 10)
	if scope, ok := intercept.TargetScopeFromContext(ctx); ok {
		if scope.TaskID == "" && scope.ConversationID > 0 {
			if err := s.validateTaskExpertTargetScope(ctx, taskID, scope.ConversationID); err != nil {
				return nil, err
			}
			return ctx, nil
		}
		if scope.TaskID != id || scope.ConversationID != 0 {
			return nil, fmt.Errorf("会话目标审批上下文与任务 %s 不一致", id)
		}
		return ctx, nil
	}
	if s.m == nil {
		return nil, fmt.Errorf("会话目标审批运行时未就绪")
	}
	task, ok := s.m.Task(id)
	if !ok {
		return nil, fmt.Errorf("任务 %s 已删除或归档", id)
	}
	return intercept.WithTargetScope(ctx, task.targetScope(wait)), nil
}

// Reuse BaaRai's live block rules, exemptions, pins and DNS decisions. This
// check sees the persisted URL that a session_id hides from the normal hook.
func (s *Server) sessionRoECheck(ctx context.Context, rawURL string) (string, error) {
	if res := intercept.GateRenderedURL(ctx, "session_target", rawURL); res.Code != "" {
		return "", fmt.Errorf("%s", guard.TargetBlockMessage(res))
	}
	return "", nil
}

// The same authorization is repeated on each operation. In particular a
// handoff revoked after lookup cannot keep using an already acquired handle.
type targetCheckedSession struct {
	session.Session
	prepare func(context.Context) (context.Context, error)
}

type sessionAuthorizationError struct{ err error }

func (e *sessionAuthorizationError) Error() string { return e.err.Error() }
func (e *sessionAuthorizationError) Unwrap() error { return e.err }

func (s *targetCheckedSession) authorize(ctx context.Context) (context.Context, error) {
	ctx, err := s.prepare(ctx)
	if err != nil {
		return nil, &sessionAuthorizationError{err: err}
	}
	return ctx, nil
}

// HTTP drivers report protocol errors as text. Treat a native target refusal
// as an authorization result, never as evidence that the endpoint is dead.
func sessionAuthorizationFailed(err error) bool {
	var authorization *sessionAuthorizationError
	if errors.As(err, &authorization) {
		return true
	}
	if err == nil {
		return false
	}
	for _, code := range []string{intercept.TargetApprovalPending, intercept.TargetDenied, intercept.TargetGateUnavailable, intercept.TargetRuleBlocked, intercept.TargetResolveFailed, intercept.TargetTooMany} {
		if strings.Contains(err.Error(), code) {
			return true
		}
	}
	return false
}

func (s *targetCheckedSession) Test(ctx context.Context) error {
	ctx, err := s.authorize(ctx)
	if err != nil {
		return err
	}
	return s.Session.Test(ctx)
}

func (s *targetCheckedSession) Exec(ctx context.Context, command string, timeout time.Duration) (string, string, error) {
	ctx, err := s.authorize(ctx)
	if err != nil {
		return "", "", err
	}
	return s.Session.Exec(ctx, command, timeout)
}

func (s *targetCheckedSession) ReadFile(ctx context.Context, path string) ([]byte, error) {
	ctx, err := s.authorize(ctx)
	if err != nil {
		return nil, err
	}
	return s.Session.ReadFile(ctx, path)
}

func (s *targetCheckedSession) WriteFile(ctx context.Context, path string, data []byte) error {
	ctx, err := s.authorize(ctx)
	if err != nil {
		return err
	}
	return s.Session.WriteFile(ctx, path, data)
}

// Runtime-owned tunnel recovery has no agent context. Bind its remote I/O to
// the ledger's task, never to the creating task's pins or a global exemption.
func (s *Server) prepareTunnelSession(ctx context.Context, taskID, sessionID int64) (context.Context, error) {
	if taskID <= 0 {
		return nil, fmt.Errorf("隧道会话需要有效任务上下文")
	}
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID > 0 && ri.TaskID != taskID {
		return nil, fmt.Errorf("隧道任务上下文不一致")
	}
	ri.TaskID = taskID
	ctx = agent.WithRunInfo(ctx, ri)
	ctx, err := s.sessionTargetContext(ctx, taskID, 0)
	if err != nil {
		return nil, err
	}
	return s.taskSessionContext(ctx, sessionID)
}
