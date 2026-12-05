package llmrec

import (
	"context"
	"fmt"
	"github.com/hexsen929/openai/db"
	"iter"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/memcontext"
)

type memoryPrivacyProbe struct{ t *testing.T }

func (p memoryPrivacyProbe) Complete(ctx context.Context, request llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if CaptureFrom(ctx) != nil {
		p.t.Fatal("memory scope retained raw capture")
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("synthetic private response")}}, "stop", llm.Usage{InputTokens: 7, OutputTokens: 3}, nil
}
func (p memoryPrivacyProbe) Stream(ctx context.Context, request llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		if CaptureFrom(ctx) != nil {
			p.t.Fatal("memory stream retained raw capture")
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}
func TestMemoryRecallSuppressesEnclosingWireCaptureWithoutChangingOrdinaryCalls(t *testing.T) {
	ctx, capture := NewCapture(t.Context())
	if CaptureFrom(ctx) != capture {
		t.Fatal("ordinary capture changed")
	}
	ctx = memcontext.WithMetadataOnly(ctx)
	if CaptureFrom(ctx) != nil {
		t.Fatal("private capture exposed")
	}
	recorder := Wrap(memoryPrivacyProbe{t}, nil, "fixture", "fixture", "", "", func() bool { return true })
	request := llm.CompletionRequest{System: []string{memcontext.FormatBlock("synthetic private note", []memcontext.Reference{{ID: 7, Version: 1}})}}
	message, _, usage, err := recorder.Complete(ctx, request)
	if err != nil || usage.InputTokens != 7 || !strings.Contains(message.Text(), "private response") {
		t.Fatal("business response or usage changed", err)
	}
	for _, err := range recorder.Stream(ctx, request) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if capture.RawRequest() != "" || capture.RawResponse() != "" {
		t.Fatal("private memory copied into debug capture")
	}
}

func TestMemoryRecordingKeepsUsageWithoutPersistingBodies(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	name := fmt.Sprintf("memory-private-%d", time.Now().UnixNano())
	defer pg.Exec(`DELETE FROM llm_records WHERE profile_name=$1`, name)
	defer pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, name)
	recorder := Wrap(memoryPrivacyProbe{t}, pg, "fixture", name, "", "", func() bool { return true })
	ctx, cancel := memcontext.WithRecall(t.Context(), []memcontext.Reference{{ID: 7, Version: 1}}, func(context.Context) error { return nil })
	defer cancel()
	request := llm.CompletionRequest{System: []string{memcontext.FormatBlock("synthetic private recall", memcontext.References(ctx))}}
	if _, _, _, err = recorder.Complete(ctx, request); err != nil {
		t.Fatal(err)
	}
	var bodies, usage int
	if err = pg.QueryRow(`SELECT count(*) FROM llm_records WHERE profile_name=$1`, name).Scan(&bodies); err != nil || bodies != 0 {
		t.Fatal("memory bodies persisted", bodies, err)
	}
	if err = pg.QueryRow(`SELECT count(*) FROM llm_usage WHERE profile_name=$1 AND input_tokens=7 AND output_tokens=3`, name).Scan(&usage); err != nil || usage != 1 {
		t.Fatal("memory usage lost", usage, err)
	}
}
