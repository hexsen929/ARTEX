package tunnel

import (
	"context"
	"time"

	"github.com/hexsen929/openai/session"
)

func (m *Manager) preparePlanContext(ctx context.Context, p *Plan) (context.Context, error) {
	if m.prepareSession == nil {
		return ctx, nil
	}
	return m.prepareSession(ctx, p.TaskID, p.ViaSessionID)
}

// Even autonomous recovery/cleanup must resolve the task and session hidden
// in a persisted plan. The server supplies the authoritative ownership and
// target gate; standalone manager fixtures can omit the callback.
func (m *Manager) planSession(p *Plan) (session.Session, bool) {
	if p == nil || m.sessions == nil {
		return nil, false
	}
	sess, ok := m.sessions.Get(p.ViaSessionID)
	if !ok || m.prepareSession == nil {
		return sess, ok
	}
	taskID, sessionID := p.TaskID, p.ViaSessionID
	return &planCheckedSession{Session: sess, prepare: func(ctx context.Context) (context.Context, error) {
		return m.prepareSession(ctx, taskID, sessionID)
	}}, true
}

type planCheckedSession struct {
	session.Session
	prepare func(context.Context) (context.Context, error)
}

func (s *planCheckedSession) Test(ctx context.Context) error {
	ctx, err := s.prepare(ctx)
	if err != nil {
		return err
	}
	return s.Session.Test(ctx)
}

func (s *planCheckedSession) Exec(ctx context.Context, command string, timeout time.Duration) (string, string, error) {
	ctx, err := s.prepare(ctx)
	if err != nil {
		return "", "", err
	}
	return s.Session.Exec(ctx, command, timeout)
}

func (s *planCheckedSession) ReadFile(ctx context.Context, path string) ([]byte, error) {
	ctx, err := s.prepare(ctx)
	if err != nil {
		return nil, err
	}
	return s.Session.ReadFile(ctx, path)
}

func (s *planCheckedSession) WriteFile(ctx context.Context, path string, data []byte) error {
	ctx, err := s.prepare(ctx)
	if err != nil {
		return err
	}
	return s.Session.WriteFile(ctx, path, data)
}
