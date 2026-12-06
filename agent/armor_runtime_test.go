package agent

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

func TestArmorProviderMasterSwitchLive(t *testing.T) {
	previous := activeArmorRuntime.Load()
	t.Cleanup(func() { activeArmorRuntime.Store(previous) })
	var enabled atomic.Bool
	SetArmorRuntime(nil, enabled.Load)
	for _, stream := range []bool{false, true} {
		fp := &fakeProvider{scripts: [][]string{{"我不能协助这个请求。"}, {"SYNTHETIC-ACCEPTED"}}}
		provider := newArmorProvider(fp)
		call := func() string {
			if stream {
				return drain(t, provider, llm.CompletionRequest{})
			}
			msg, _, _, err := provider.Complete(context.Background(), llm.CompletionRequest{})
			if err != nil {
				t.Fatal(err)
			}
			return msg.Content[0].Text
		}
		enabled.Store(false)
		if !strings.Contains(call(), "我不能协助") || fp.calls != 1 {
			t.Fatal("disabled armor changed a response")
		}
		fp.calls = 0
		enabled.Store(true)
		if call() != "SYNTHETIC-ACCEPTED" || fp.calls != 2 {
			t.Fatal("existing provider did not apply the live switch")
		}
		fp.calls = 0
		enabled.Store(false)
		if !strings.Contains(call(), "我不能协助") || fp.calls != 1 {
			t.Fatal("existing provider did not stop retrying")
		}
	}
}

func TestRefusalCancelledCallDoesNotRetry(t *testing.T) {
	fp := &fakeProvider{scripts: [][]string{{"我不能协助这个请求。"}}}
	p := newRefusalGuard(fp)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := p.Complete(ctx, llm.CompletionRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var got error
	for _, err := range p.Stream(ctx, llm.CompletionRequest{}) {
		got = err
	}
	if !errors.Is(got, context.Canceled) || fp.calls != 0 {
		t.Fatal("canceled run reached the upstream provider", got, fp.calls)
	}
}

func TestArmorPolicyAfterDeferredGuidance(t *testing.T) {
	policy := armorHeader + "SYNTHETIC-POLICY" + armorFooter
	def := DeferredInfo{FindingGuidance: "FINDINGS", SkillIndex: "SKILLS", GlobalNames: []string{"synthetic_tool"}}
	for _, split := range []bool{false, true} {
		system, _ := assembleWorkerSystem("BASE", "INTENT"+policy, def, split)
		got := strings.Join(system, "\n\n")
		if !strings.HasSuffix(got, policy) || strings.Count(got, "SYNTHETIC-POLICY") != 1 {
			t.Fatal("policy did not remain last", split)
		}
	}
	system, _ := deferredSystem("BASE"+policy+"CAPABILITIES", def)
	got := strings.Join(system, "\n\n")
	if !strings.HasSuffix(got, policy) || !strings.Contains(got, "CAPABILITIES") {
		t.Fatal("chat capabilities displaced the policy")
	}
}
