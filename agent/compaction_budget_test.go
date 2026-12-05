package agent

import (
	"context"
	"errors"
	"iter"
	"reflect"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

type compactionBudgetProvider struct {
	complete func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error)
}

func (p compactionBudgetProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	return p.complete(ctx, req)
}

func (p compactionBudgetProvider) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	panic("compaction must use Complete")
}

func TestCompactorRecoversThinkingOnlyWithinBoundedBudget(t *testing.T) {
	for _, stop := range []string{"max_tokens", "length", "end_turn"} {
		t.Run(stop, func(t *testing.T) {
			var limits []int
			prov := compactionBudgetProvider{complete: func(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
				limits = append(limits, req.MaxTokens)
				if req.Thinking != "" {
					t.Fatal("must preserve the profile's thinking mode")
				}
				if len(limits) == 1 {
					return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockThinking, Thinking: "Private reasoning is not a digest."}}}, stop, llm.Usage{OutputTokens: 1500}, nil
				}
				return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("Verified summary (#10,#11).")}}, "end_turn", llm.Usage{OutputTokens: 20}, nil
			}}
			g, b, nodes := sampleCompactionInputs()
			body, err := NewCompactor(prov, "synthetic").compress(context.Background(), g, b, nodes)
			if err != nil || body != "Verified summary (#10,#11)." || !reflect.DeepEqual(limits, []int{1500, 8192}) {
				t.Fatalf("body=%q err=%v limits=%v", body, err, limits)
			}
		})
	}
}

func TestCompactorDoesNotLoopOrUseThinkingAsDigest(t *testing.T) {
	for _, thinking := range []bool{false, true} {
		calls := 0
		prov := compactionBudgetProvider{complete: func(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
			calls++
			msg := llm.Message{Role: llm.RoleAssistant}
			if thinking {
				msg.Content = []llm.ContentBlock{{Type: llm.BlockThinking, Thinking: "Not a summary."}}
			}
			return msg, "length", llm.Usage{OutputTokens: req.MaxTokens}, nil
		}}
		g, b, nodes := sampleCompactionInputs()
		body, err := NewCompactor(prov, "synthetic").compress(context.Background(), g, b, nodes)
		if body != "" || err == nil || calls != 2 || !strings.Contains(err.Error(), "limit=8192") {
			t.Fatalf("body=%q err=%v calls=%d", body, err, calls)
		}
	}
}

func TestCompactorDoesNotRetryProviderErrorsOrUnexplainedEmptyBody(t *testing.T) {
	for _, providerErr := range []error{nil, errors.New("provider: status 401: invalid token")} {
		calls := 0
		prov := compactionBudgetProvider{complete: func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
			calls++
			return llm.Message{}, "end_turn", llm.Usage{}, providerErr
		}}
		g, b, nodes := sampleCompactionInputs()
		body, err := NewCompactor(prov, "synthetic").compress(context.Background(), g, b, nodes)
		if body != "" || err == nil || calls != 1 || providerErr != nil && !errors.Is(err, providerErr) {
			t.Fatalf("body=%q err=%v calls=%d", body, err, calls)
		}
	}
}

func TestCompactorKeepsShortBodyAndRefusalAtOriginalBudget(t *testing.T) {
	for _, stop := range []string{"end_turn", "refusal", "tool_use"} {
		calls := 0
		prov := compactionBudgetProvider{complete: func(_ context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
			calls++
			if req.MaxTokens != 1500 {
				t.Fatalf("unnecessary larger budget: %d", req.MaxTokens)
			}
			if stop == "end_turn" {
				return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("Concise summary.")}}, stop, llm.Usage{OutputTokens: 10}, nil
			}
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockThinking, Thinking: "Not a summary."}}}, stop, llm.Usage{OutputTokens: 1500}, nil
		}}
		g, b, nodes := sampleCompactionInputs()
		body, err := NewCompactor(prov, "synthetic").compress(context.Background(), g, b, nodes)
		if calls != 1 || stop == "end_turn" && (err != nil || body != "Concise summary.") || stop != "end_turn" && (err == nil || body != "") {
			t.Fatalf("stop=%s body=%q err=%v calls=%d", stop, body, err, calls)
		}
	}
}

func TestCompactorHonorsCancellationBeforeCallingProviderOrStartingBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	prov := compactionBudgetProvider{complete: func(context.Context, llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		t.Fatal("cancelled compaction called its provider")
		return llm.Message{}, "", llm.Usage{}, nil
	}}
	c := NewCompactor(prov, "synthetic")
	g, b, nodes := sampleCompactionInputs()
	if _, err := c.compress(ctx, g, b, nodes); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	// A cancelled batch must stop before loading or superseding any stored graph.
	c.minor(ctx, nil)
	c.major(ctx, nil)
}
