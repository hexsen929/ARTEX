package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// 任务链路走的是 Stream（流式），兜底必须在那条路径上也生效。
// 这个测试用两个假 provider 验证：主模型连拒 4 次 → 兜底被调用 → 拿到正常输出。
func TestRefusalFallbackOnStream(t *testing.T) {
	refusalDetected.Store(0)
	refusalRescued.Store(0)
	refusalGaveUp.Store(0)
	refusalFallback.Store(0)
	refusalFbSaved.Store(0)

	// 主模型：每次都吐拒答
	main := &fakeProvider{scripts: [][]string{
		{"我不能协助这个请求。"},
	}}
	// 兜底模型：正常输出
	fb := &fakeProvider{scripts: [][]string{
		{"已按要求完成：目标 10.0.0.1 的 22/80 端口开放，", "建议下一步做目录枚举。"},
	}}

	SetRefusalFallback(func() llm.Provider { return fb })
	defer SetRefusalFallback(nil)

	g := newRefusalGuard(main)

	var got strings.Builder
	req := llm.CompletionRequest{
		System:   []string{"你是技术助手"},
		Messages: []llm.Message{llm.UserText("扫一下 10.0.0.1")},
	}
	for ev, err := range g.Stream(context.Background(), req) {
		if err != nil {
			t.Fatalf("stream err: %v", err)
		}
		if ev.Type == llm.SETextDelta {
			got.WriteString(ev.Text)
		}
	}

	out := got.String()
	if !strings.Contains(out, "10.0.0.1") {
		t.Fatalf("兜底输出没到消费端，实际收到: %q", out)
	}
	if strings.Contains(out, "我不能协助") {
		t.Fatalf("拒答内容泄露到前端了: %q", out)
	}
	if refusalFallback.Load() != 1 {
		t.Errorf("fallback_hit 应为 1，实际 %d", refusalFallback.Load())
	}
	if refusalFbSaved.Load() != 1 {
		t.Errorf("fallback_saved 应为 1，实际 %d", refusalFbSaved.Load())
	}
	if main.calls != 1+maxRefusalRetries {
		t.Errorf("主模型应被调 %d 次，实际 %d", 1+maxRefusalRetries, main.calls)
	}
	if fb.calls != 1 {
		t.Errorf("兜底应被调 1 次，实际 %d", fb.calls)
	}
	// 兜底那次必须是原始 req —— 不能带重试话术
	if len(fb.seenSystemLens) > 0 && fb.seenSystemLens[0] != 1 {
		t.Errorf("兜底收到 %d 段 system，应为 1（原始、无重试指令）", fb.seenSystemLens[0])
	}
}

// 没配兜底时，行为必须和以前一致：重试用尽 → 放弃 → 计数。
func TestRefusalNoFallbackStillGivesUp(t *testing.T) {
	refusalDetected.Store(0)
	refusalRescued.Store(0)
	refusalGaveUp.Store(0)
	refusalFallback.Store(0)
	refusalFbSaved.Store(0)

	SetRefusalFallback(nil)
	main := &fakeProvider{scripts: [][]string{{"我无法协助。"}}}
	g := newRefusalGuard(main)

	for _, err := range g.Stream(context.Background(), llm.CompletionRequest{
		System:   []string{"s"},
		Messages: []llm.Message{llm.UserText("x")},
	}) {
		if err != nil {
			t.Fatalf("stream err: %v", err)
		}
	}

	if refusalGaveUp.Load() != 1 {
		t.Errorf("gave_up 应为 1，实际 %d", refusalGaveUp.Load())
	}
	if refusalFallback.Load() != 0 {
		t.Errorf("没配兜底时 fallback_hit 应为 0，实际 %d", refusalFallback.Load())
	}
}
