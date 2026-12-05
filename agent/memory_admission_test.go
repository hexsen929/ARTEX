package agent

import (
	"context"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/memcontext"
	"iter"
	"strings"
	"testing"
)

type memoryFixtureProvider struct {
	complete func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error)
	stream   func(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error]
}

func (p memoryFixtureProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return p.complete(ctx, req)
}
func (p memoryFixtureProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	if p.stream != nil {
		return p.stream(ctx, req)
	}
	return func(yield func(llm.StreamEvent, error) bool) {
		_, _, _, err := p.Complete(ctx, req)
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, err)
	}
}

func TestMemoryPrimaryRecallDoesNotMutateCheckpointOrAuxiliaryRequests(t *testing.T) {
	old := currentMemoryRecall()
	t.Cleanup(func() { SetMemoryRecall(old) })
	revision := 0
	SetMemoryRecall(func(context.Context, RunInfo, string, llm.CompletionRequest) (MemoryRecallResult, error) {
		revision++
		return MemoryRecallResult{Block: "fixture memory", References: []memcontext.Reference{{ID: 7, Version: int64(revision)}}, Revalidate: func(context.Context) error { return nil }}, nil
	})
	calls := 0
	provider := memoryFixtureProvider{complete: func(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		calls++
		if len(req.System) != 2 || !strings.Contains(req.System[1], "fixture memory") || !memcontext.MetadataOnly(ctx) {
			t.Fatal("primary call lost memory isolation")
		}
		return llm.Message{}, "stop", llm.Usage{}, nil
	}}
	opts := agentcore.Options{Provider: provider, SystemPrompt: []string{"baseline rules"}}
	ctx := attachMemory(WithRunInfo(t.Context(), RunInfo{TaskID: 42}), &opts, "worker")
	input := llm.CompletionRequest{System: []string{"baseline rules"}}
	for i := 0; i < 2; i++ {
		if _, _, _, err := opts.Deps.CallModelSync(ctx, input); err != nil {
			t.Fatal(err)
		}
	}
	if revision != 2 || calls != 2 || len(input.System) != 1 || len(opts.SystemPrompt) != 1 {
		t.Fatal("memory persisted in checkpoint or was not refreshed")
	}
}
