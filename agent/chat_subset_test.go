package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
	"iter"
	"testing"
)

type subsetProbe struct{ request llm.CompletionRequest }

func (p *subsetProbe) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	p.request = req
	return func(yield func(llm.StreamEvent, error) bool) {
		yield(llm.StreamEvent{Type: llm.SETextDelta, Text: "saved review only"}, nil)
		yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: "end_turn"}, nil)
	}
}
func (p *subsetProbe) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.request = req
	return llm.Message{Role: llm.RoleAssistant}, "end_turn", llm.Usage{}, nil
}
func TestRestrictedChatAssemblesOnlyNativeBoundSelectionTools(t *testing.T) {
	oldAug, oldResolve := ToolAugment(), ToolResolve()
	defer SetToolAugment(oldAug)
	defer SetToolResolve(oldResolve)
	SetToolAugment(func(context.Context, string) ([]actool.CoreTool, DeferredInfo, func()) {
		t.Fatal("restricted turn assembled MCP or Skill defaults")
		return nil, DeferredInfo{}, nil
	})
	SetToolResolve(func(_ context.Context, _ string, tools []actool.CoreTool) []actool.CoreTool { return tools })
	p := &subsetProbe{}
	chat := NewChatAgent(p, "fixture", t.TempDir(), nil, 100000)
	ctx := WithChatToolSubset(t.Context(), nil)
	if _, err := chat.Chat(ctx, "reporter", "conv-restricted-fixture", "review saved records", 2, 0, true, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(p.request)
	for _, name := range []string{`"Bash"`, `"WebFetch"`, `"Skill"`, `"web_search"`, `"Read"`} {
		if bytes.Contains(raw, []byte(name)) {
			t.Fatalf("restricted turn acquired %s", name)
		}
	}
}
