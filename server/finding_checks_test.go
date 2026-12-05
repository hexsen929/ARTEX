package server

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

func TestIndependentCheckHTTPConversationSnapshotAndResult(t *testing.T) {
	s, fid := newRetestServer(t)
	if err := s.seedFindingVerifier(); err != nil {
		t.Fatal(err)
	}
	agent.SetToolAugment(func(context.Context, string) ([]actool.CoreTool, agent.DeferredInfo, func()) {
		return s.findingCheckTools(), agent.DeferredInfo{}, func() {}
	})
	agent.SetPromptOverride(func(string) (string, bool) { return agent.VerifierDefaultPrompt, true })
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM conversations WHERE id IN (SELECT conversation_id FROM finding_checks WHERE finding_id=$1)`, fid)
	})
	var calls atomic.Int32
	setRetestProvider(s, retestProvider{complete: func(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		n := calls.Add(1)
		name, input := "get_finding_check_context", `{}`
		if n == 2 {
			data, _ := json.Marshal(req.Messages)
			if !bytes.Contains(data, []byte("original proof")) || !bytes.Contains(data, []byte("verifier_checklist")) {
				t.Error("verifier did not receive source snapshot and counterevidence checklist")
			}
			name, input = "record_finding_check_result", `{"verdict":"verified","summary":"independent fixture confirmation","evidence":"replayed synthetic baseline/control; the unique fixture marker differs"}`
		}
		if n > 2 {
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("verification saved")}}, "end_turn", llm.Usage{}, nil
		}
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: strconv.Itoa(int(n)), Name: name, Input: json.RawMessage(input)}}}, "tool_use", llm.Usage{}, nil
	}})
	w := retestRequest(s.startFindingCheck, "POST", fid, `{}`)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	waitRetestIdle(t, s)
	checks, err := s.m.pg.ListFindingChecks(fid)
	if err != nil || len(checks) != 1 || checks[0].Status != "completed" || checks[0].Verdict != "verified" || !checks[0].Applied {
		t.Fatal(checks, err)
	}
	f, _ := s.m.pg.GetFinding(fid)
	if f.Status != db.FindingConfirmed || f.VerificationStatus != db.VerificationVerified || f.Evidence != "original proof" {
		t.Fatal(f)
	}
	w = retestRequest(s.listFindingChecks, "GET", fid, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), `"snapshot"`) {
		t.Fatal("history leaked source snapshot", w.Code, w.Body.String())
	}
}

func TestIndependentCheckAutomaticModeIsExplicit(t *testing.T) {
	for _, value := range []string{"", "off", "typo", "AUTO"} {
		if findingVerifyAutoEnabled(value) {
			t.Fatal("unknown automatic mode enabled scheduling", value)
		}
	}
	if !findingVerifyAutoEnabled("auto") {
		t.Fatal("configured auto mode disabled")
	}
}

func TestIndependentCheckHoldsTaskBarrierUntilCancelledConversationSeals(t *testing.T) {
	s, fid := newRetestServer(t)
	if err := s.seedFindingVerifier(); err != nil {
		t.Fatal(err)
	}
	s.engine = NewEngine(s.m)
	task, err := s.m.CreateTask("synthetic verifier barrier", "fixture goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(taskID) })
	if _, err := s.m.pg.Exec(`UPDATE findings SET task_id=$2 WHERE id=$1`, fid, taskID); err != nil {
		t.Fatal(err)
	}
	check, conv, _, err := s.m.pg.CreateFindingCheck(t.Context(), fid, db.FindingCheckKindVerify)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.m.pg.DeleteConversation(conv.ID) })
	ctx, finish, err := s.prepareFindingCheckTurn(t.Context(), conv)
	if err != nil || finish == nil || s.engine.inflightCount(task.ID) != 1 {
		t.Fatal("check did not acquire task operation", err)
	}
	if !s.engine.BeginDelete(task.ID) {
		t.Fatal("could not install archive/delete barrier")
	}
	t.Cleanup(func() { s.engine.AbortDelete(task.ID, false) })
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("archive barrier did not cancel independent verifier")
	}
	if s.engine.inflightCount(task.ID) != 1 {
		t.Fatal("operation released before the conversation sealed its result")
	}
	finish("completed", "")
	if s.engine.inflightCount(task.ID) != 0 {
		t.Fatal("sealed verifier retained task operation")
	}
	checks, err := s.m.pg.ListFindingChecks(fid)
	if err != nil || len(checks) != 1 || checks[0].ID != check.ID || checks[0].Status != "stopped" {
		t.Fatal("cancelled check was not preserved as stopped history", checks, err)
	}
}

func TestRetestHoldsTaskBarrierThroughAsynchronousCancellation(t *testing.T) {
	s, fid := newRetestServer(t)
	s.engine = NewEngine(s.m)
	task, err := s.m.CreateTask("synthetic retest barrier", "fixture goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(taskID) })
	if _, err := s.m.pg.Exec(`UPDATE findings SET task_id=$2 WHERE id=$1`, fid, taskID); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	setRetestProvider(s, retestProvider{complete: func(ctx context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		close(entered)
		<-ctx.Done()
		return llm.Message{}, "", llm.Usage{}, ctx.Err()
	}})
	w := retestRequest(s.startFindingRetest, "POST", fid, `{}`)
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("retest did not enter its model call")
	}
	if s.engine.inflightCount(task.ID) != 1 {
		t.Fatal("asynchronous retest did not hold task operation")
	}
	if !s.engine.BeginDelete(task.ID) {
		t.Fatal("could not install archive/delete barrier")
	}
	t.Cleanup(func() { s.engine.AbortDelete(task.ID, false) })
	waitRetestIdle(t, s)
	if s.engine.inflightCount(task.ID) != 0 {
		t.Fatal("cancelled retest retained source task operation")
	}
	rows, err := s.m.pg.ListFindingRetests(fid)
	if err != nil || len(rows) != 1 || rows[0].Status != "stopped" {
		t.Fatal("interrupted retest was not sealed before archive", rows, err)
	}
	t.Cleanup(func() {
		for _, row := range rows {
			if row.ConversationID != nil {
				_ = s.m.pg.DeleteConversation(*row.ConversationID)
			}
		}
	})
}
