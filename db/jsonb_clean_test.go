package db

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJsonbClean(t *testing.T) {
	// A marshaled payload carrying a NUL byte (e.g. captured HTTP/tool output).
	b, err := json.Marshal(map[string]string{"body": "ab\x00cd"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `\u0000`) {
		t.Fatalf("precondition: marshaled JSON should contain the NUL escape, got %s", b)
	}

	cleaned := jsonbClean(b)
	if strings.Contains(string(cleaned), `\u0000`) {
		t.Fatalf("jsonbClean left a NUL escape jsonb rejects: %s", cleaned)
	}

	// Result must stay valid JSON with the NUL simply dropped.
	var out map[string]string
	if err := json.Unmarshal(cleaned, &out); err != nil {
		t.Fatalf("cleaned bytes are not valid JSON: %v (%s)", err, cleaned)
	}
	if out["body"] != "abcd" {
		t.Fatalf("expected NUL stripped to \"abcd\", got %q", out["body"])
	}

	// A NUL escape typed literally in source text (doubled backslash) is preserved.
	lit := []byte(`{"body":"\\u0000"}`)
	if got := jsonbClean(lit); string(got) != string(lit) {
		t.Fatalf("literal \\\\u0000 must be untouched, got %s", got)
	}

	// No NUL escape → returned unchanged.
	plain := []byte(`{"body":"hello"}`)
	if got := jsonbClean(plain); string(got) != string(plain) {
		t.Fatalf("plain JSON must be untouched, got %s", got)
	}
}

func TestJsonbCleanSurrogateEscapes(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"high", `{"body":"\ud800"}`, `{"body":"\ufffd"}`},
		{"low", `{"body":"\udfff"}`, `{"body":"\ufffd"}`},
		{"high_then_text", `{"body":"\ud800abc"}`, `{"body":"\ufffdabc"}`},
		{"high_high_low", `{"body":"\uD800\uD801\uDC00"}`, `{"body":"\ufffd\uD801\uDC00"}`},
		{"nul_between_surrogates", `{"body":"\ud800\u0000\udc00"}`, `{"body":"\ufffd\ufffd"}`},
		{"valid_pair", `{"body":"\uD83D\uDE00"}`, `{"body":"\uD83D\uDE00"}`},
		{"literal_escapes", `{"body":"\\ud800\\udc00\\u0000"}`, `{"body":"\\ud800\\udc00\\u0000"}`},
		{"backslash_then_high", `{"body":"\\\ud800"}`, `{"body":"\\\ufffd"}`},
		{"surrogate_key_and_number", `{"\ud800":{"n":9007199254740993,"s":"\udfff"}}`, `{"\ufffd":{"n":9007199254740993,"s":"\ufffd"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !json.Valid([]byte(tc.input)) {
				t.Fatal("fixture must pass encoding/json, like provider RawMessage")
			}
			got := jsonbClean([]byte(tc.input))
			if string(got) != tc.want || !json.Valid(got) {
				t.Fatalf("cleaned=%s want=%s", got, tc.want)
			}
			if again := jsonbClean(got); string(again) != string(got) {
				t.Fatalf("cleaning was not idempotent: %s", again)
			}
		})
	}
}
