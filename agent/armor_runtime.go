package agent

import (
	"context"
	"iter"
	"sync/atomic"

	"github.com/Autumn-27/norma/llm"
)

type armorRuntime struct {
	prompt  func(string) string
	enabled func() bool
}

var activeArmorRuntime atomic.Pointer[armorRuntime]

// SetArmorRuntime installs live settings readers; providers already in use read
// the master switch on their next call, without rebuilding task/model routers.
func SetArmorRuntime(prompt func(string) string, enabled func() bool) {
	activeArmorRuntime.Store(&armorRuntime{prompt: prompt, enabled: enabled})
}

func armorRuntimeEnabled() bool {
	r := activeArmorRuntime.Load()
	return r != nil && r.enabled != nil && r.enabled()
}

type armorProvider struct {
	inner llm.Provider
	guard llm.Provider
}

func newArmorProvider(inner llm.Provider) llm.Provider {
	return &armorProvider{inner: inner, guard: newRefusalGuard(inner)}
}

func (p *armorProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	if armorRuntimeEnabled() {
		return p.guard.Stream(ctx, req)
	}
	return p.inner.Stream(ctx, req)
}

func (p *armorProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if armorRuntimeEnabled() {
		return p.guard.Complete(ctx, req)
	}
	return p.inner.Complete(ctx, req)
}
