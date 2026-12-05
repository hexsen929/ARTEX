package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
)

type expertEvalRecorder struct {
	*sessionScopeRecorder
	output  string
	code    string
	timeout time.Duration
}

func (s *expertEvalRecorder) Eval(_ context.Context, code string, timeout time.Duration) (string, error) {
	s.calls.Add(1)
	s.code, s.timeout = code, timeout
	return s.output, nil
}

func TestTargetCheckedSessionEvalRechecksAuthorizationAndCapability(t *testing.T) {
	recorder := &expertEvalRecorder{sessionScopeRecorder: &sessionScopeRecorder{id: 1}, output: "synthetic PHP output"}
	denied := false
	handle := &targetCheckedSession{Session: recorder, prepare: func(ctx context.Context) (context.Context, error) {
		if denied {
			return nil, errors.New("synthetic revoked authorization")
		}
		return ctx, nil
	}}
	out, err := handle.Eval(t.Context(), "echo 'fixture';", time.Second)
	if err != nil || out != recorder.output || recorder.calls.Load() != 1 || recorder.code != "echo 'fixture';" || recorder.timeout != time.Second {
		t.Fatal("PHP evaluation was not delegated through the authorized handle", out, err)
	}
	denied = true
	if _, err := handle.Eval(t.Context(), "must not execute", time.Second); !sessionAuthorizationFailed(err) || recorder.calls.Load() != 1 {
		t.Fatal("a retained eval handle bypassed revoked authorization", err)
	}
	handle = &targetCheckedSession{Session: recorder.sessionScopeRecorder, prepare: func(ctx context.Context) (context.Context, error) { return ctx, nil }}
	if _, err := handle.Eval(t.Context(), "echo 'fixture';", time.Second); err == nil || !strings.Contains(err.Error(), "plaintext PHP eval") || recorder.calls.Load() != 1 {
		t.Fatal("an unsupported session pretended to evaluate PHP", err)
	}
}

func TestExpertSessionListRequiresTaskAndReturnsOnlyOwnedOrHandedOffMetadata(t *testing.T) {
	g := newGateServer(t)
	owner := g.newTask(t, db.TaskCreateOptions{})
	other := g.newTask(t, db.TaskCreateOptions{})
	owned := seedSessionScopeFixture(t, g, owner)
	create := func(task *Task, suffix string) int64 {
		t.Helper()
		rec := &db.SessionRecord{Kind: "http_php", URL: "http://sensitive-user:sensitive-password@192.0.2.42:8080/private-" + suffix + "?token=sensitive-token", Secret: json.RawMessage(`{"password":"sensitive-session-key"}`), Lang: "php", Status: db.SessionAlive, CreatedByTask: taskRef(t, task).TaskID}
		id, err := g.s.sessStore.Create(t.Context(), rec)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = g.s.sessStore.Delete(context.Background(), id) })
		g.s.sessReg.Add(&sessionScopeRecorder{id: id})
		return id
	}
	shared, hidden := create(other, "shared"), create(other, "hidden")
	if err := g.s.sessStore.BindTask(t.Context(), shared, taskRef(t, owner).TaskID); err != nil {
		t.Fatal(err)
	}
	tool := g.s.expertListSessionsTool()
	if output, failed := callTool(t, tool, t.Context(), `{}`, nil); !failed {
		t.Fatal("taskless list accessed sessions", output)
	}
	ctx := sessionToolContext(t, owner)
	if output, failed := callTool(t, tool, ctx, fmt.Sprintf(`{"task_id":%d}`, taskRef(t, other).TaskID), nil); !failed {
		t.Fatal("list silently accepted a model-selected task", output)
	}
	output, failed := callTool(t, tool, ctx, `{}`, nil)
	if failed {
		t.Fatal(output)
	}
	for _, secret := range []string{"sensitive-user", "sensitive-password", "sensitive-token", "sensitive-session-key", "/private-"} {
		if strings.Contains(output, secret) {
			t.Fatal("session listing leaked connection material", secret)
		}
	}
	var result struct {
		Sessions []struct {
			ID int64 `json:"id"`
		} `json:"sessions"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for _, row := range result.Sessions {
		seen[row.ID] = true
	}
	if result.Count != 2 || !seen[owned.id] || !seen[shared] || seen[hidden] {
		t.Fatal("list crossed task ownership or lost an explicit handoff", output)
	}
}

func TestExpertSessionEvalEnforcesTaskOwnershipPinsAndOutputLimit(t *testing.T) {
	g := newGateServer(t)
	on := true
	owner := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	other := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	base := seedSessionScopeFixture(t, g, owner)
	recorder := &expertEvalRecorder{sessionScopeRecorder: base, output: strings.Repeat("x", maxSessionToolOutput+17)}
	g.s.sessReg.Add(recorder)
	tool := g.s.expertSessionEvalTool()
	input := fmt.Sprintf(`{"session_id":%d,"code":"echo PHP_VERSION;"}`, base.id)
	if out, failed := callTool(t, tool, t.Context(), input, nil); !failed || recorder.calls.Load() != 0 {
		t.Fatal("taskless eval accessed the session", out)
	}
	if out, failed := callTool(t, tool, sessionToolContext(t, other), input, nil); !failed || recorder.calls.Load() != 0 {
		t.Fatal("eval used another task's session without handoff", out)
	}
	ctx := sessionToolContext(t, owner)
	if out, failed := callTool(t, tool, ctx, input, nil); !failed || !strings.Contains(out, intercept.TargetApprovalPending) || recorder.calls.Load() != 0 {
		t.Fatal("eval bypassed target approval", out)
	}
	approveSessionFixtureTarget(t, g, owner)
	out, failed := callTool(t, tool, ctx, input, nil)
	var result struct {
		Stdout    string `json:"stdout"`
		Truncated bool   `json:"truncated"`
	}
	if failed || json.Unmarshal([]byte(out), &result) != nil || !result.Truncated || len(result.Stdout) > maxSessionToolOutput+200 || recorder.calls.Load() != 1 || recorder.timeout != 15*time.Second || recorder.code != "echo PHP_VERSION;" {
		t.Fatal("authorized eval did not preserve driver output/limits", failed, len(out), recorder.calls.Load())
	}
	pins, err := g.m.pg.ListTargetPins(taskRef(t, owner))
	if err != nil || len(pins) != 1 {
		t.Fatal(pins, err)
	}
	if _, err := g.m.pg.RevokeTargetPin(taskRef(t, owner), pins[0].ID); err != nil {
		t.Fatal(err)
	}
	if out, failed := callTool(t, tool, ctx, input, nil); !failed || !strings.Contains(out, intercept.TargetApprovalPending) || recorder.calls.Load() != 1 {
		t.Fatal("eval retained a revoked target pin", out)
	}
	for _, invalid := range []string{`null`, `{}`, input + `{}`, fmt.Sprintf(`{"session_id":%d,"code":"echo 1;","timeout":121}`, base.id), fmt.Sprintf(`{"session_id":%d,"code":"echo 1;","task_id":%d}`, base.id, taskRef(t, other).TaskID)} {
		if out, failed := callTool(t, tool, ctx, invalid, nil); !failed || recorder.calls.Load() != 1 {
			t.Fatal("invalid input reached eval", out)
		}
	}
}
