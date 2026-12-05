package agent

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/norma/llm"
)

const defaultCallTimeoutSeconds = 600

// The limit covers one logical model call, including SDK retries and the whole
// response stream. A parent task deadline or operator cancellation always wins.
// Zero explicitly disables the limit; malformed and overflowing values use the
// default instead of silently constructing an already-expired duration.
func callTimeoutFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv("OPENAI_LLM_CALL_TIMEOUT"))
	if raw == "" {
		return defaultCallTimeoutSeconds * time.Second
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds < 0 || seconds > int64((1<<63-1)/time.Second) {
		slog.Warn("[llm-call] invalid OPENAI_LLM_CALL_TIMEOUT; using default", "seconds", raw, "default", defaultCallTimeoutSeconds)
		return defaultCallTimeoutSeconds * time.Second
	}
	return time.Duration(seconds) * time.Second
}

// CallTimeoutError identifies an expired model-call wall clock while its parent
// context remains alive. Callers can distinguish it from a stopped task with
// errors.As, while errors.Is still recognizes context.DeadlineExceeded.
type CallTimeoutError struct {
	Provider string
	Model    string
	Timeout  time.Duration
	Elapsed  time.Duration
}

func (e *CallTimeoutError) Error() string {
	return fmt.Sprintf("llm call_timeout: %s/%s exceeded %s (elapsed %s)", e.Provider, e.Model, e.Timeout, e.Elapsed.Round(time.Millisecond))
}

func (e *CallTimeoutError) Unwrap() error { return context.DeadlineExceeded }

// CallTimeout marks a provider-call timeout for the pool without making that
// lower-level package depend on the agent package.
func (e *CallTimeoutError) CallTimeout() bool { return true }

type callTimeoutProvider struct {
	inner    llm.Provider
	timeout  time.Duration
	provider string
	model    string
}

func wrapCallTimeout(inner llm.Provider, c Config) llm.Provider {
	if inner == nil {
		return nil
	}
	limit := callTimeoutFromEnv()
	if limit == 0 {
		return inner
	}
	return &callTimeoutProvider{inner: inner, timeout: limit, provider: c.Provider(), model: c.Model}
}

func (p *callTimeoutProvider) resultError(parent, call context.Context, err error, start time.Time) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	if call.Err() == context.DeadlineExceeded {
		return &CallTimeoutError{Provider: p.provider, Model: p.model, Timeout: p.timeout, Elapsed: time.Since(start)}
	}
	return err
}

func (p *callTimeoutProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		start := time.Now()
		call, cancel := context.WithTimeout(ctx, p.timeout)
		defer cancel() // also closes the HTTP stream when the consumer stops early
		for event, err := range p.inner.Stream(call, req) {
			err = p.resultError(ctx, call, err, start)
			if err != nil {
				yield(llm.StreamEvent{}, err)
				return
			}
			if !yield(event, nil) {
				return
			}
		}
		// A provider may close its iterator quietly on cancellation. Never report
		// that truncated response as a successful model completion.
		if err := p.resultError(ctx, call, nil, start); err != nil {
			yield(llm.StreamEvent{}, err)
		}
	}
}

func (p *callTimeoutProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	start := time.Now()
	call, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	message, stop, usage, err := p.inner.Complete(call, req)
	if err = p.resultError(ctx, call, err, start); err != nil {
		return llm.Message{}, "", usage, err
	}
	return message, stop, usage, nil
}
