package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/llmrec"
)

func responsesFixtureEvent(name, data string) string {
	return "event: " + name + "\ndata: " + data + "\n\n"
}

func TestResponsesStreamRejectsIncompleteWireResponse(t *testing.T) {
	complete := responsesFixtureEvent("response.completed", `{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":2,"output_tokens":1}}}`)
	delta := responsesFixtureEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"OK"}`)
	cases := []struct {
		name, contentType, body, text string
		wantError, unexpectedEOF      bool
	}{
		{"valid", "text/event-stream; charset=utf-8", delta + complete, "OK", false, false},
		{"empty", "text/event-stream", "", "", true, true},
		{"missing_terminal", "text/event-stream", responsesFixtureEvent("response.created", `{"type":"response.created"}`), "", true, true},
		{"partial_text", "text/event-stream", delta, "OK", true, true},
		{"json_in_stream_mode", "application/json", `{"status":"completed","output_text":"OK"}`, "", true, false},
		{"malformed_terminal", "text/event-stream", responsesFixtureEvent("response.completed", `{invalid}`), "", true, true},
		{"explicit_error", "text/event-stream", responsesFixtureEvent("response.failed", `{"type":"response.failed","error":{"message":"fixture failure"}}`), "", true, false},
		{"type_only_events", "text/event-stream", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n", "OK", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/responses" {
					t.Errorf("path=%s", r.URL.Path)
				}
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			provider, err := (Config{Format: llm.FormatOpenAIResponses, BaseURL: srv.URL, Model: "fixture", APIKey: "local-fixture-key", Retry: RetryConfig{ConnectAttempts: -1}}).NewProvider()
			if err != nil {
				t.Fatal(err)
			}
			ctx, capt := llmrec.NewCapture(context.Background())
			var text strings.Builder
			var streamErr error
			for event, err := range provider.Stream(ctx, llm.CompletionRequest{Messages: []llm.Message{llm.UserText("Reply OK")}}) {
				if err != nil {
					streamErr = err
					break
				}
				if event.Type == llm.SETextDelta {
					text.WriteString(event.Text)
				}
			}
			if (streamErr != nil) != tc.wantError || text.String() != tc.text {
				t.Fatalf("text=%q error=%v, want text=%q error=%v", text.String(), streamErr, tc.text, tc.wantError)
			}
			if tc.unexpectedEOF && !errors.Is(streamErr, io.ErrUnexpectedEOF) {
				t.Fatalf("error=%v, want unexpected EOF", streamErr)
			}
			if !tc.wantError && capt.RawResponse() != tc.body {
				t.Fatal("validation changed captured wire bytes")
			}
		})
	}
}

func TestResponsesStreamGuardPreservesNonStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}],"usage":{"input_tokens":2,"output_tokens":1}}`)
	}))
	defer srv.Close()
	provider, err := (Config{Format: llm.FormatOpenAIResponses, BaseURL: srv.URL, Model: "fixture", APIKey: "local-fixture-key"}).NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	msg, _, usage, err := provider.Complete(context.Background(), llm.CompletionRequest{Messages: []llm.Message{llm.UserText("Reply OK")}})
	if err != nil || msg.Text() != "OK" || usage.InputTokens != 2 || usage.OutputTokens != 1 {
		t.Fatalf("text=%q usage=%+v error=%v", msg.Text(), usage, err)
	}
}
