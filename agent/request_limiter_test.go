package agent

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

func TestRequestLimiterCountsEachHTTPAttempt(t *testing.T) {
	limiter := &RequestLimiter{}
	if err := limiter.configure(2, 0); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var arrivals []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		arrivals = append(arrivals, time.Now())
		mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()

	client, err := quotaAwareHTTPClientWithLimiter("", "", "", limiter)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		response, err := client.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}
	if len(arrivals) != 3 {
		t.Fatalf("received %d requests, want 3", len(arrivals))
	}
	if elapsed := arrivals[2].Sub(arrivals[0]); elapsed < 900*time.Millisecond {
		t.Fatalf("three attempts passed the 2/s limit too quickly: %v", elapsed)
	}
}

func TestRequestLimiterAppliesToProviderConnectionRetries(t *testing.T) {
	var arrivals []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		arrivals = append(arrivals, time.Now())
		if len(arrivals) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":"synthetic overload"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"fixture","object":"chat.completion","model":"fixture","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer server.Close()
	provider, err := (Config{
		Format: llm.FormatOpenAI, BaseURL: server.URL, APIKey: "synthetic-key", Model: "fixture",
		RatePerSecond: 1, NoRefusalGuard: true,
		Retry: RetryConfig{ConnectAttempts: 1, ConnectInterval: time.Millisecond},
	}).NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = provider.Complete(t.Context(), llm.CompletionRequest{Messages: []llm.Message{llm.UserText("hello")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(arrivals) != 2 || arrivals[1].Sub(arrivals[0]) < 900*time.Millisecond {
		t.Fatalf("provider retry bypassed actual-request rate gate: %v", arrivals)
	}
}

func TestRequestLimiterRejectsInvalidRatesAndHonorsCancellation(t *testing.T) {
	for _, rate := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := (&RequestLimiter{}).configure(rate, 0); err == nil {
			t.Errorf("configure(%v) unexpectedly succeeded", rate)
		}
	}
	limiter := &RequestLimiter{}
	if err := limiter.configure(0.5, 0); err != nil {
		t.Fatal(err)
	}
	if err := limiter.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := limiter.wait(ctx); err == nil {
		t.Fatal("wait should return when its context expires")
	}
}
