package agent

import (
	"testing"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/db"
)

func TestTaskChatContextIsExplicitAndDoesNotShareMutableToolSlices(t *testing.T) {
	if len(taskChatToolsFrom(t.Context())) != 0 {
		t.Fatal("ordinary chat received task tools")
	}
	if chatCapabilityNoticeFrom(t.Context()) != "" {
		t.Fatal("ordinary chat inherited an expert capability notice")
	}
	tools := []actool.CoreTool{NewToolSet(nil, "fixture").addIntent()}
	ctx := WithTaskChatTools(t.Context(), tools)
	ctx = WithChatCapabilityNotice(ctx, "Host-owned fixture capability contract")
	if chatCapabilityNoticeFrom(ctx) != "Host-owned fixture capability contract" {
		t.Fatal("host capability notice was lost")
	}
	tools[0] = nil
	got := taskChatToolsFrom(ctx)
	if len(got) != 1 || got[0] == nil {
		t.Fatal("caller mutated the tool context")
	}
	got[0] = nil
	if taskChatToolsFrom(ctx)[0] == nil {
		t.Fatal("reader mutated the tool context")
	}
	ctx = WithTaskChatConstraints(ctx, []db.Constraint{{Kind: "deny", Text: "synthetic constraint"}})
	if taskChatConstraintsFrom(ctx) == "" {
		t.Fatal("task constraints missing")
	}
	ctx = WithTaskChatProxy(ctx, "task-proxy", "fixture-ca")
	if address, cert := taskChatProxyFrom(ctx, "global", "global-ca"); address != "task-proxy" || cert != "fixture-ca" {
		t.Fatal("task proxy fell back to global")
	}
}
