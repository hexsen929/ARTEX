package server

import (
	"context"
	"fmt"
	"iter"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

type expertExecutionProbe struct{ calls atomic.Int64 }

func (p *expertExecutionProbe) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	p.calls.Add(1)
	return func(yield func(llm.StreamEvent, error) bool) {
		if yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "Synthetic fixture response"}, nil) {
			yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil)
		}
	}
}

func (p *expertExecutionProbe) Complete(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.calls.Add(1)
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("Synthetic fixture response")}}, "end_turn", llm.Usage{}, nil
}

// A disabled template must stop at the request/queue boundary, before a user
// message, triggered conversation or model turn can be created. The cancelled
// fixture suppresses its scheduler; no provider or tool workload is used here.
func TestDisabledExpertCannotStartManualOrQueuedTurns(t *testing.T) {
	g := newGateServer(t)
	const key = "reverser"
	role, err := g.m.pg.CreateAgent(key, "Synthetic expert", "execution gate fixture")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.m.pg.DeleteAgent(key) })
	c, err := g.m.pg.CreateConversation(key, "Existing expert history", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.m.pg.DeleteConversation(c.ID) })
	if _, err = g.m.pg.AppendConvActivity(c.ID, db.Activity{Worker: key, Kind: "user", Summary: "Saved history", Detail: "Synthetic saved history"}); err != nil {
		t.Fatal(err)
	}
	w := reportPortRequest(t, g.s, g.token, http.MethodPost, "/api/expert-templates/"+key+"/enabled", map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	role, err = g.m.pg.GetAgentByKey(key)
	if err != nil || role == nil || role.Enabled {
		t.Fatal("expert was not disabled", role, err)
	}
	w = reportPortRequest(t, g.s, g.token, http.MethodPost, "/api/conversations", map[string]any{"agent_key": key, "title": "Must not be created"})
	if w.Code != http.StatusConflict {
		t.Fatal("disabled expert accepted a new conversation", w.Code, w.Body.String())
	}
	w = reportPortRequest(t, g.s, g.token, http.MethodPost, fmt.Sprintf("/api/conversations/%d/messages", c.ID), map[string]any{"message": "Must not be persisted"})
	if w.Code != http.StatusConflict {
		t.Fatal("disabled expert accepted a new message", w.Code, w.Body.String())
	}
	activities, _, err := g.m.pg.ConvActivityList(c.ID, 0, 100)
	if err != nil || len(activities) != 1 || activities[0].Summary != "Saved history" {
		t.Fatal("rejected send changed saved history", activities, err)
	}
	// A non-nil agent makes this exercise the enablement gate instead of the
	// unrelated "no model configured" branch. The probe never uses tools or a
	// network and must remain uncalled.
	probe := &expertExecutionProbe{}
	g.s.cfgMu.Lock()
	g.s.chatAgent = agent.NewChatAgent(probe, "fixture", g.m.dir, nil, 1000)
	g.s.cfgMu.Unlock()
	g.s.StartTriggeredRun(key, "Rejected trigger", "Synthetic event", 0, false, "", "")
	g.s.queueMu.Lock()
	queued, active := len(g.s.triggerQ[key]), g.s.triggerActive[key]
	g.s.queueMu.Unlock()
	if queued != 0 || active != 0 {
		t.Fatalf("disabled expert entered trigger queue: queued=%d active=%d", queued, active)
	}
	var before int
	if err = g.m.pg.QueryRow(`SELECT count(*) FROM conversations WHERE agent_key=$1`, key).Scan(&before); err != nil {
		t.Fatal(err)
	}
	g.s.runTriggeredRun(triggeredRun{agentKey: key, title: "Already queued before disable", message: "Synthetic queued event"})
	var after int
	if err = g.m.pg.QueryRow(`SELECT count(*) FROM conversations WHERE agent_key=$1`, key).Scan(&after); err != nil || after != before {
		t.Fatalf("an old queued trigger created a conversation: before=%d after=%d err=%v", before, after, err)
	}
	// Also cover a turn whose cancellation context was registered just before
	// disable committed. It must recheck persisted state and clear busy markers.
	busyKey := g.s.convBusyKey(c.ID)
	ctx, cancel := context.WithCancelCause(t.Context())
	g.s.chatMu.Lock()
	g.s.chatBusy[busyKey] = true
	g.s.chatCancel[busyKey] = cancel
	g.s.chatMu.Unlock()
	g.s.runConversationTurn(ctx, cancel, c, "Must not run", busyKey)
	g.s.chatMu.Lock()
	busy, registered := g.s.chatBusy[busyKey], g.s.chatCancel[busyKey] != nil
	g.s.chatMu.Unlock()
	if busy || registered || ctx.Err() == nil {
		t.Fatal("rejected turn retained busy/cancellation state", busy, registered, ctx.Err())
	}
	if calls := probe.calls.Load(); calls != 0 {
		t.Fatalf("disabled expert reached the model %d times", calls)
	}
}

func TestExpertEnablementDoesNotGateOtherCustomRoles(t *testing.T) {
	g := newGateServer(t)
	key := fmt.Sprintf("other_role_%d", time.Now().UnixNano())
	if _, err := g.m.pg.CreateAgent(key, "Synthetic native custom role", "outside expert templates"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.m.pg.DeleteAgent(key) })
	if _, err := g.m.pg.Exec(`UPDATE agents SET enabled=false WHERE key=$1`, key); err != nil {
		t.Fatal(err)
	}
	w := reportPortRequest(t, g.s, g.token, http.MethodPost, "/api/conversations", map[string]any{"agent_key": key, "title": "Native behavior preserved"})
	if w.Code != http.StatusOK {
		t.Fatal("expert switch changed another role's native create behavior", w.Code, w.Body.String())
	}
	conversations, err := g.m.pg.ListConversations()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range conversations {
		if c.AgentKey == key {
			t.Cleanup(func() { _ = g.m.pg.DeleteConversation(c.ID) })
		}
	}
}
