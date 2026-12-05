package session

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hexsen929/openai/intercept"
)

func TestSessionHTTPTransportBlocksMissingNativeGate(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits.Add(1) }))
	defer srv.Close()
	ctx := intercept.WithTargetScope(context.Background(), intercept.TargetScope{TaskID: "7", Enabled: func() bool { return true }})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := DirectHTTPClient(0).Do(req)
	if res != nil {
		res.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), intercept.TargetGateUnavailable) || hits.Load() != 0 {
		t.Fatalf("missing gate: response=%v err=%v hits=%d", res, err, hits.Load())
	}
}

func TestSessionHTTPTransportPreservesUngatedDirectRequests(t *testing.T) {
	// Explicit Proxy:nil must preserve the direct-session contract.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "fixture") }))
	defer srv.Close()
	client := DirectHTTPClient(0)
	defer client.CloseIdleConnections()
	res, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || string(b) != "fixture" {
		t.Fatalf("body=%q err=%v", b, err)
	}
}

func TestSessionHTTPRedirectRechecksLiveGate(t *testing.T) {
	var gated atomic.Bool
	var finalHits atomic.Int64
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { finalHits.Add(1) }))
	defer final.Close()
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gated.Store(true)
		http.Redirect(w, r, final.URL, http.StatusFound)
	}))
	defer start.Close()
	ctx := intercept.WithTargetScope(context.Background(), intercept.TargetScope{TaskID: "7", Enabled: gated.Load})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, start.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := DirectHTTPClient(0)
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	if res != nil {
		res.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), intercept.TargetGateUnavailable) || finalHits.Load() != 0 {
		t.Fatalf("redirect: err=%v finalHits=%d", err, finalHits.Load())
	}
}
