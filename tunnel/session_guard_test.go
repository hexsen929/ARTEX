package tunnel

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hexsen929/openai/session"
)

type guardedPlanFixture struct {
	calls  int
	scoped bool
}
type planScopeFixtureKey struct{}

func (*guardedPlanFixture) ID() int64    { return 42 }
func (*guardedPlanFixture) Kind() string { return "fixture" }
func (s *guardedPlanFixture) reached(ctx context.Context) {
	s.calls++
	s.scoped, _ = ctx.Value(planScopeFixtureKey{}).(bool)
}
func (s *guardedPlanFixture) Test(ctx context.Context) error { s.reached(ctx); return nil }
func (s *guardedPlanFixture) Exec(ctx context.Context, _ string, _ time.Duration) (string, string, error) {
	s.reached(ctx)
	return "", "", nil
}
func (s *guardedPlanFixture) ReadFile(ctx context.Context, _ string) ([]byte, error) {
	s.reached(ctx)
	return nil, nil
}
func (s *guardedPlanFixture) WriteFile(ctx context.Context, _ string, _ []byte) error {
	s.reached(ctx)
	return nil
}
func (*guardedPlanFixture) Close(context.Context) error { return nil }

func TestPersistedTunnelSessionChecksEachOperationAndKeepsTaskContext(t *testing.T) {
	reg := session.NewRegistry()
	remote := &guardedPlanFixture{}
	reg.Add(remote)
	deny := false
	checks := 0
	denied := errors.New("fixture grant revoked")
	m := &Manager{sessions: reg, prepareSession: func(ctx context.Context, taskID, sessionID int64) (context.Context, error) {
		checks++
		if taskID != 7 || sessionID != 42 {
			t.Fatalf("wrong persisted identity: task=%d session=%d", taskID, sessionID)
		}
		if deny {
			return nil, denied
		}
		return context.WithValue(ctx, planScopeFixtureKey{}, true), nil
	}}
	sess, ok := m.planSession(&Plan{TaskID: 7, ViaSessionID: 42})
	if !ok {
		t.Fatal("fixture session missing")
	}
	ctx := context.Background()
	operations := []func() error{
		func() error { return sess.Test(ctx) },
		func() error { _, _, err := sess.Exec(ctx, "fixture", time.Second); return err },
		func() error { _, err := sess.ReadFile(ctx, "/fixture"); return err },
		func() error { return sess.WriteFile(ctx, "/fixture", nil) },
	}
	for _, op := range operations {
		if err := op(); err != nil {
			t.Fatal(err)
		}
	}
	if checks != 4 || remote.calls != 4 || !remote.scoped {
		t.Fatalf("checks=%d calls=%d scoped=%v", checks, remote.calls, remote.scoped)
	}
	deny = true
	for _, op := range operations {
		if err := op(); !errors.Is(err, denied) {
			t.Fatalf("revoked operation: %v", err)
		}
	}
	if checks != 8 || remote.calls != 4 {
		t.Fatalf("revocation bypass: checks=%d calls=%d", checks, remote.calls)
	}
}
