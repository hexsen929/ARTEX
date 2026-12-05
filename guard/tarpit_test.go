package guard

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/hexsen929/openai/intercept"
)

func fetchInput(url string) json.RawMessage {
	raw, _ := json.Marshal(map[string]string{"url": url})
	return raw
}
func TestTarpitSharesTaskBudgetAcrossGuardsAndFiresOnce(t *testing.T) {
	notices := []TarpitNotice{}
	var mu sync.Mutex
	g1, g2 := New(), NewTargetOnly(nil)
	tracker := NewTarpitTracker(TarpitConfig{TaskID: "task-a", Budget: func() int { return 2 }, Hint: func(n TarpitNotice) { mu.Lock(); notices = append(notices, n); mu.Unlock(); _ = g1.Audit() }})
	g1.SetTarpitTracker(tracker)
	g2.SetTarpitTracker(tracker)
	ctx := intercept.WithTargetScope(context.Background(), intercept.TargetScope{TaskID: "task-a"})
	for i, g := range []*Guard{g1, g2, g1, g2} {
		raw := fetchInput("https://Example.INVALID.:" + []string{"443", "8443", "443", "443"}[i] + "/path")
		block, _, _ := g.Hooks().PreToolUse(ctx, "WebFetch", raw)
		if block {
			t.Fatal("advisory blocked fetch")
		}
	}
	if len(notices) != 1 || notices[0].Host != "example.invalid" || notices[0].Count != 2 || notices[0].Budget != 2 {
		t.Fatalf("%+v", notices)
	}
}
func TestTarpitTaskIsolationAndBlockedCallsDoNotConsumeBudget(t *testing.T) {
	counts := map[string]int{}
	makeGuard := func(task string) *Guard {
		g := New()
		g.SetTarpitTracker(NewTarpitTracker(TarpitConfig{TaskID: task, Budget: func() int { return 2 }, Hint: func(n TarpitNotice) { counts[n.TaskID]++ }}))
		return g
	}
	a, b := makeGuard("a"), makeGuard("b")
	eg := NewEgressGuard()
	eg.AddFingerprint("api_key", syntheticProtectedKey)
	a.SetEgress(eg)
	if block, _, _ := a.Hooks().PreToolUse(context.Background(), "WebFetch", fetchInput("https://fixture.invalid/?key="+syntheticProtectedKey)); !block {
		t.Fatal("secret fetch not blocked")
	}
	for _, g := range []*Guard{a, b} {
		block, _, _ := g.Hooks().PreToolUse(context.Background(), "WebFetch", fetchInput("https://fixture.invalid/1"))
		if block {
			t.Fatal("normal fetch blocked")
		}
	}
	if len(counts) != 0 {
		t.Fatal("a blocked call consumed budget", counts)
	}
	for _, g := range []*Guard{a, b} {
		g.Hooks().PreToolUse(context.Background(), "WebFetch", fetchInput("https://fixture.invalid/2"))
	}
	if counts["a"] != 1 || counts["b"] != 1 {
		t.Fatal(counts)
	}
	mismatch := intercept.WithTargetScope(context.Background(), intercept.TargetScope{TaskID: "another-task"})
	a.Hooks().PreToolUse(mismatch, "WebFetch", fetchInput("https://different.invalid/1"))
	if _, ok := a.tarpit.hosts["different.invalid"]; ok {
		t.Fatal("cross-task context was counted")
	}
}
func TestTarpitConcurrentThresholdEmitsOneNotice(t *testing.T) {
	var mu sync.Mutex
	notices := 0
	tracker := NewTarpitTracker(TarpitConfig{TaskID: "concurrent", Budget: func() int { return 10 }, Hint: func(TarpitNotice) { mu.Lock(); notices++; mu.Unlock() }})
	g := New()
	g.SetTarpitTracker(tracker)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.Hooks().PreToolUse(context.Background(), "WebFetch", fetchInput("https://fixture.invalid/"))
		}()
	}
	wg.Wait()
	if notices != 1 {
		t.Fatal(notices)
	}
}
