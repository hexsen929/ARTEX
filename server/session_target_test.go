package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
	"github.com/hexsen929/openai/session"
)

type sessionScopeRecorder struct {
	id    int64
	calls atomic.Int64
}

func (s *sessionScopeRecorder) ID() int64                  { return s.id }
func (s *sessionScopeRecorder) Kind() string               { return "http_php" }
func (s *sessionScopeRecorder) Test(context.Context) error { s.calls.Add(1); return nil }
func (s *sessionScopeRecorder) Exec(context.Context, string, time.Duration) (string, string, error) {
	s.calls.Add(1)
	return "fixture", "", nil
}
func (s *sessionScopeRecorder) ReadFile(context.Context, string) ([]byte, error) {
	s.calls.Add(1)
	return []byte("fixture"), nil
}
func (s *sessionScopeRecorder) WriteFile(context.Context, string, []byte) error {
	s.calls.Add(1)
	return nil
}
func (s *sessionScopeRecorder) Close(context.Context) error { return nil }

func seedSessionScopeFixture(t *testing.T, g *gateServer, owner *Task) *sessionScopeRecorder {
	t.Helper()
	g.s.sessStore = db.NewSessionStore(g.m.pg, []byte("synthetic-session-scope-test-key"))
	g.s.sessReg = session.NewRegistry()
	rec := &db.SessionRecord{Kind: "http_php", URL: "http://192.0.2.42:8080/session-fixture", Secret: json.RawMessage(`{"fixture":true}`), Lang: "php", Status: db.SessionAlive, CreatedByTask: taskRef(t, owner).TaskID}
	id, err := g.s.sessStore.Create(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = g.m.pg.Exec(`DELETE FROM sessions WHERE id=$1`, id) })
	remote := &sessionScopeRecorder{id: id}
	g.s.sessReg.Add(remote)
	return remote
}

func sessionToolContext(t *testing.T, task *Task) context.Context {
	t.Helper()
	return agent.WithRunInfo(gatedCtx(task, 0), agent.RunInfo{TaskID: taskRef(t, task).TaskID})
}

func approveSessionFixtureTarget(t *testing.T, g *gateServer, task *Task) {
	t.Helper()
	id, _, _, ok := openTargetRequest(t, g.m.pg, task.ID, "192.0.2.42:8080")
	if !ok {
		t.Fatal("session target approval was not opened")
	}
	if code, out := g.do(t, "POST", fmt.Sprintf("/api/intercept/pending/%d/decide", id), `{"decision":"allowed"}`); code != 200 {
		t.Fatalf("approve session target: %d %v", code, out)
	}
}

func TestSessionIDToolsRecheckPersistedTargetAndRevokedPin(t *testing.T) {
	g := newGateServer(t)
	on := true
	task := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	remote := seedSessionScopeFixture(t, g, task)
	ctx := sessionToolContext(t, task)
	cases := []struct {
		tool  actool.CoreTool
		input string
	}{
		{g.s.sessionExecTool(), fmt.Sprintf(`{"session_id":%d,"command":"fixture"}`, remote.id)},
		{g.s.sessionReadTool(), fmt.Sprintf(`{"session_id":%d,"path":"/fixture"}`, remote.id)},
		{g.s.sessionWriteTool(), fmt.Sprintf(`{"session_id":%d,"path":"/fixture","content":"fixture"}`, remote.id)},
	}
	for _, tc := range cases {
		if targets := intercept.ExtractTargets(tc.tool.Name(), []byte(tc.input)); len(targets) != 0 {
			t.Fatalf("fixture unexpectedly exposes a target: %+v", targets)
		}
		out, failed := callTool(t, tc.tool, ctx, tc.input, nil)
		if !failed || !strings.Contains(out, intercept.TargetApprovalPending) || remote.calls.Load() != 0 {
			t.Fatalf("%s: failed=%v out=%s calls=%d", tc.tool.Name(), failed, out, remote.calls.Load())
		}
	}
	approveSessionFixtureTarget(t, g, task)
	for _, tc := range cases {
		if out, failed := callTool(t, tc.tool, ctx, tc.input, nil); failed {
			t.Fatalf("approved %s: %s", tc.tool.Name(), out)
		}
	}
	if remote.calls.Load() != 3 {
		t.Fatalf("calls=%d, want 3", remote.calls.Load())
	}
	handle, err := g.s.lookupTaskSession(ctx, remote.id)
	if err != nil {
		t.Fatal(err)
	}
	pins, err := g.m.pg.ListTargetPins(taskRef(t, task))
	if err != nil || len(pins) != 1 {
		t.Fatalf("pins=%+v err=%v", pins, err)
	}
	if _, err = g.m.pg.RevokeTargetPin(taskRef(t, task), pins[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = handle.ReadFile(ctx, "/fixture"); err == nil || !strings.Contains(err.Error(), intercept.TargetApprovalPending) || remote.calls.Load() != 3 {
		t.Fatalf("retained handle after revoke: err=%v calls=%d", err, remote.calls.Load())
	}
	// A new block rule must also stop an old session handle.
	rule, err := g.m.pg.Assets().CreateTaskInterceptRule(taskRef(t, task).TaskID, "block", "exact_ip", "192.0.2.42", "synthetic fixture", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = g.m.pg.Assets().DeleteTaskInterceptRule(taskRef(t, task).TaskID, rule.ID) })
	if _, err = handle.ReadFile(ctx, "/fixture"); err == nil || !strings.Contains(err.Error(), intercept.TargetRuleBlocked) || remote.calls.Load() != 3 {
		t.Fatalf("retained handle after block: err=%v calls=%d", err, remote.calls.Load())
	}
}

func TestManagedSessionHTTPDialRechecksFreshDNSWithoutReusingConnection(t *testing.T) {
	g := newGateServer(t)
	on := true
	task := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	srv, hits, _, port := countingServer(t)
	resolver := &countingResolver{answers: map[string][]string{"session.example.com": {"203.0.113.7"}}}
	g.m.interceptor.SetResolver(resolver)
	dialer := newRouteDialer(g)
	dialer.route("203.0.113.7:"+port, srv.Listener.Addr().String())
	dialer.route("203.0.113.9:"+port, srv.Listener.Addr().String())
	client := session.DirectHTTPClient(time.Second)
	defer client.CloseIdleConnections()
	key := "session.example.com:" + port
	fetch := func() error {
		req, err := http.NewRequestWithContext(gatedCtx(task, 0), http.MethodGet, "http://"+key+"/fixture", nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if res != nil {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
		}
		return err
	}
	if err := fetch(); err == nil || !strings.Contains(err.Error(), intercept.TargetApprovalPending) || hits.Load() != 0 {
		t.Fatalf("before approval: err=%v hits=%d", err, hits.Load())
	}
	id, _, _, ok := openTargetRequest(t, g.m.pg, task.ID, key)
	if !ok {
		t.Fatal("HTTP session did not open target approval")
	}
	decide(t, g, id, "allowed")
	if err := fetch(); err != nil || hits.Load() != 1 {
		t.Fatalf("approved dial: err=%v hits=%d", err, hits.Load())
	}
	if calls := dialer.calls(); len(calls) != 1 || calls[0] != "203.0.113.7:"+port {
		t.Fatalf("wrong actual dial: %v", calls)
	}
	resolver.set("session.example.com", "203.0.113.9")
	if err := fetch(); err == nil || !strings.Contains(err.Error(), intercept.TargetApprovalPending) || hits.Load() != 1 {
		t.Fatalf("DNS changed: err=%v hits=%d", err, hits.Load())
	}
	if calls := dialer.calls(); len(calls) != 1 {
		t.Fatalf("unapproved DNS answer reached base dialer: %v", calls)
	}
}

func TestSessionHandoffRequiresOwnerAndIndependentTargetApproval(t *testing.T) {
	g := newGateServer(t)
	on := true
	owner := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	child := g.newTask(t, db.TaskCreateOptions{TargetGate: &on, SourceTaskIDs: []int64{taskRef(t, owner).TaskID}})
	stranger := g.newTask(t, db.TaskCreateOptions{})
	grandchild := g.newTask(t, db.TaskCreateOptions{SourceTaskIDs: []int64{taskRef(t, child).TaskID}})
	remote := seedSessionScopeFixture(t, g, owner)
	ownerCtx, childCtx := sessionToolContext(t, owner), sessionToolContext(t, child)
	if _, err := g.s.lookupTaskSession(ownerCtx, remote.id); err == nil || !strings.Contains(err.Error(), intercept.TargetApprovalPending) {
		t.Fatalf("owner target was not gated: %v", err)
	}
	approveSessionFixtureTarget(t, g, owner)
	if _, err := g.s.lookupTaskSession(childCtx, remote.id); err == nil {
		t.Fatal("data inheritance granted remote control")
	}
	input := fmt.Sprintf(`{"session_id":%d,"task_id":%s}`, remote.id, child.ID)
	if out, failed := callTool(t, g.s.sessionHandoffTool(), ownerCtx, input, nil); failed {
		t.Fatalf("owner handoff: %s", out)
	}
	if _, err := g.s.lookupTaskSession(childCtx, remote.id); err == nil || !strings.Contains(err.Error(), intercept.TargetApprovalPending) {
		t.Fatalf("child inherited pins: %v", err)
	}
	approveSessionFixtureTarget(t, g, child)
	handle, err := g.s.lookupTaskSession(childCtx, remote.id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.ReadFile(childCtx, "/fixture"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ctx    context.Context
		target string
	}{{ownerCtx, stranger.ID}, {childCtx, grandchild.ID}} {
		input := fmt.Sprintf(`{"session_id":%d,"task_id":%s}`, remote.id, tc.target)
		if out, failed := callTool(t, g.s.sessionHandoffTool(), tc.ctx, input, nil); !failed {
			t.Fatalf("unauthorized delegation succeeded: %s", out)
		}
	}
	if _, err := g.s.sessStore.UnbindTask(context.Background(), taskRef(t, child).TaskID, remote.id); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.ReadFile(childCtx, "/fixture"); err == nil || remote.calls.Load() != 1 {
		t.Fatalf("retained grant after revoke: %v calls=%d", err, remote.calls.Load())
	}
}

func TestSessionHandoffManagementRoutesRequireAuthenticationAndSupportRevocation(t *testing.T) {
	g := newGateServer(t)
	owner := g.newTask(t, db.TaskCreateOptions{})
	target := g.newTask(t, db.TaskCreateOptions{})
	remote := seedSessionScopeFixture(t, g, owner)
	path := fmt.Sprintf("/api/sessions/%d/handoff", remote.id)
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		url := path
		if method == http.MethodDelete {
			url += "/" + target.ID
		}
		rec := httptest.NewRecorder()
		g.s.Handler().ServeHTTP(rec, httptest.NewRequest(method, url, strings.NewReader(`{"task_id":1}`)))
		if rec.Code != 401 {
			t.Fatalf("%s unauthenticated status=%d", method, rec.Code)
		}
	}
	if code, out := g.do(t, "POST", path, fmt.Sprintf(`{"task_id":%s}`, target.ID)); code != 200 || out["target_approval_inherited"] != false {
		t.Fatalf("grant=%d %+v", code, out)
	}
	if code, out := g.do(t, "GET", path, ""); code != 200 || len(out["task_ids"].([]any)) != 1 {
		t.Fatalf("list=%d %+v", code, out)
	}
	if code, out := g.do(t, "DELETE", path+"/"+owner.ID, ""); code != 409 {
		t.Fatalf("owner revoke=%d %+v", code, out)
	}
	if code, out := g.do(t, "DELETE", path+"/"+target.ID, ""); code != 200 || out["removed"] != true {
		t.Fatalf("revoke=%d %+v", code, out)
	}
	if ok, err := g.s.sessStore.TaskCanUse(context.Background(), remote.id, taskRef(t, target).TaskID); err != nil || ok {
		t.Fatalf("revoked permission=%v err=%v", ok, err)
	}
}

func TestOperatorSessionProbeDoesNotMarkUnapprovedEndpointDead(t *testing.T) {
	g := newGateServer(t)
	on := true
	owner := g.newTask(t, db.TaskCreateOptions{TargetGate: &on})
	remote := seedSessionScopeFixture(t, g, owner)
	path := fmt.Sprintf("/api/sessions/%d/probe?task_id=%s", remote.id, owner.ID)
	if code, out := g.do(t, "POST", path, ""); code != 403 || !strings.Contains(fmt.Sprint(out["error"]), intercept.TargetApprovalPending) {
		t.Fatalf("operator unapproved probe: %d %+v", code, out)
	}
	rec, err := g.s.sessStore.Get(context.Background(), remote.id)
	if err != nil || rec.Status != db.SessionAlive || remote.calls.Load() != 0 {
		t.Fatalf("authorization changed liveness: record=%+v err=%v calls=%d", rec, err, remote.calls.Load())
	}
}

func TestRetainedSessionHandleStopsAfterDriverReplacement(t *testing.T) {
	g := newGateServer(t)
	owner := g.newTask(t, db.TaskCreateOptions{})
	remote := seedSessionScopeFixture(t, g, owner)
	ctx := sessionToolContext(t, owner)
	handle, err := g.s.lookupTaskSession(ctx, remote.id)
	if err != nil {
		t.Fatal(err)
	}
	replacement := &sessionScopeRecorder{id: remote.id}
	g.s.sessReg.Add(replacement)
	if _, err := handle.ReadFile(ctx, "/fixture"); err == nil || remote.calls.Load() != 0 || replacement.calls.Load() != 0 {
		t.Fatalf("replaced driver was still usable: err=%v old=%d new=%d", err, remote.calls.Load(), replacement.calls.Load())
	}
}

func TestReconRejectsUnrecognizedOutputWithoutRecordingFact(t *testing.T) {
	g := newGateServer(t)
	owner := g.newTask(t, db.TaskCreateOptions{})
	remote := seedSessionScopeFixture(t, g, owner)
	ri := agent.RunInfo{TaskID: taskRef(t, owner).TaskID, ExplorationID: owner.ExpID}
	ctx := agent.WithRunInfo(sessionToolContext(t, owner), ri)
	// Task creation already inserts its origin as a fact. Recon must preserve
	// that baseline while adding no confirmed observation from arbitrary text.
	var before int
	if err := g.m.pg.QueryRow(`SELECT count(*) FROM exploration_nodes WHERE exploration_id=$1 AND kind='fact'`, owner.ExpID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := g.s.runSessionRecon(ctx, remote.id, "linux"); err == nil || !strings.Contains(err.Error(), "no recognized observations") {
		t.Fatalf("unrecognized command output accepted: %v", err)
	}
	var facts, confirmed int
	if err := g.m.pg.QueryRow(`SELECT count(*),count(*) FILTER (WHERE state='confirmed') FROM exploration_nodes WHERE exploration_id=$1 AND kind='fact'`, owner.ExpID).Scan(&facts, &confirmed); err != nil || facts != before || confirmed != 0 {
		t.Fatalf("failed observation recorded a fact: before=%d after=%d confirmed=%d err=%v", before, facts, confirmed, err)
	}
	if remote.calls.Load() != 5 {
		t.Fatalf("recognition fixture did not reach all passive parsers: calls=%d", remote.calls.Load())
	}
}
