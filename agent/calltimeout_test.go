package agent

import (
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

type timeoutFixtureProvider struct {
	quiet bool
	seen  context.Context
}

func (p *timeoutFixtureProvider) Stream(ctx context.Context, _ llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.seen = ctx
		<-ctx.Done()
		if !p.quiet {
			yield(llm.StreamEvent{}, ctx.Err())
		}
	}
}

func (p *timeoutFixtureProvider) Complete(ctx context.Context, _ llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.seen = ctx
	<-ctx.Done()
	if p.quiet {
		return llm.Message{}, "end_turn", llm.Usage{}, nil
	}
	return llm.Message{}, "", llm.Usage{}, ctx.Err()
}

func TestCallTimeoutCancelsStreamingAndNonStreamingProviders(t *testing.T) {
	for _, quiet := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			inner := &timeoutFixtureProvider{quiet: quiet}
			p := &callTimeoutProvider{inner: inner, timeout: 5 * time.Millisecond, provider: "fixture", model: "fixture"}
			var got error
			if stream {
				for _, err := range p.Stream(t.Context(), llm.CompletionRequest{}) {
					got = err
				}
			} else {
				_, _, _, got = p.Complete(t.Context(), llm.CompletionRequest{})
			}
			var timeout *CallTimeoutError
			if !errors.As(got, &timeout) || !errors.Is(got, context.DeadlineExceeded) {
				t.Fatalf("quiet=%v stream=%v: %T %v", quiet, stream, got, got)
			}
			if inner.seen == nil || inner.seen.Err() == nil || t.Context().Err() != nil {
				t.Fatal("model call was not cancelled independently of its task")
			}
		}
	}
}

func TestCallTimeoutPreservesParentCancellationAndEarlierDeadline(t *testing.T) {
	for _, cancelFirst := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		if cancelFirst {
			cancel()
		}
		p := &callTimeoutProvider{inner: &timeoutFixtureProvider{}, timeout: time.Hour}
		_, _, _, err := p.Complete(ctx, llm.CompletionRequest{})
		cancel()
		var timeout *CallTimeoutError
		if errors.As(err, &timeout) || !errors.Is(err, ctx.Err()) {
			t.Fatalf("parent cancellation was misclassified: %T %v", err, err)
		}
	}
}

func TestCallTimeoutEnvironmentValidation(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want time.Duration
	}{{"", 600 * time.Second}, {"0", 0}, {"17", 17 * time.Second}, {"-1", 600 * time.Second}, {"bad", 600 * time.Second}, {"9223372036854775807", 600 * time.Second}} {
		t.Setenv("OPENAI_LLM_CALL_TIMEOUT", tc.raw)
		if got := callTimeoutFromEnv(); got != tc.want {
			t.Fatalf("%q: %s, want %s", tc.raw, got, tc.want)
		}
	}
}
