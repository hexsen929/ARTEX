package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/memcontext"
)

func TestMemoryActualRetryRevalidatesBeforeSendingBody(t *testing.T) {
	var requests, checks atomic.Int32
	var invalid atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		invalid.Store(true)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(503)
		io.WriteString(w, `{"error":{"message":"synthetic retry trigger"}}`)
	}))
	defer upstream.Close()
	cfg := ConfigFrom("openai", "fixture", upstream.URL, "synthetic-fixture-key", "")
	cfg.Retry.ConnectAttempts = 3
	cfg.Retry.ConnectInterval = time.Millisecond
	provider, err := cfg.NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := memcontext.WithRecall(t.Context(), []memcontext.Reference{{ID: 7, Version: 1}}, func(context.Context) error {
		checks.Add(1)
		if invalid.Load() {
			return &memcontext.StaleError{}
		}
		return nil
	})
	defer cancel()
	_, _, _, err = provider.Complete(ctx, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("synthetic fixture")}})
	if err == nil || requests.Load() != 1 || checks.Load() < 2 || memcontext.ErrorFrom(ctx) == nil {
		t.Fatal("stale body retried", requests.Load(), checks.Load(), err)
	}
}
