package llmrec

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/guard"
)

func TestProtectedRecorderCopyRedactsAllBodyAndErrorFields(t *testing.T) {
	const secret = "synthetic-recorder-platform-key-4421"
	eg := guard.NewEgressGuard()
	eg.AddFingerprint("api_key", secret)
	ctx := guard.WithEgressProtection(context.Background(), eg)
	record := &db.LLMRecord{RequestBody: `{"input":"` + secret + `"}`, ResponseBody: `{"text":"` + secret + `"}`, RawRequest: `{"raw":"` + secret + `"}`, RawResponse: "data: {\"raw\":\"" + secret + "\"}\n\n", Error: "upstream echoed " + secret, InputTokens: 7, OutputTokens: 3}
	protectRecord(ctx, record)
	raw, _ := json.Marshal(record)
	if strings.Contains(string(raw), secret) {
		t.Fatal("record copy retained protected content")
	}
	if !json.Valid([]byte(record.RequestBody)) || !json.Valid([]byte(record.ResponseBody)) {
		t.Fatal("normalized bodies are not valid JSON")
	}
	if record.InputTokens != 7 || record.OutputTokens != 3 {
		t.Fatal("usage was altered")
	}
}
func TestProtectedRecorderDetectsEscapedSSEPayload(t *testing.T) {
	const secret = "平台合成密钥-0384"
	eg := guard.NewEgressGuard()
	eg.AddFingerprint("api_key", secret)
	ctx := guard.WithEgressProtection(context.Background(), eg)
	wire := `data: {"delta":"\u5e73\u53f0\u5408\u6210\u5bc6\u94a5-0384"}` + "\n\n"
	if safe := safeRawRecord(ctx, wire); safe == wire {
		t.Fatal("escaped SSE secret was retained")
	}
	normal := "data: {\"delta\":\"harmless\"}\n\n"
	if safe := safeRawRecord(ctx, normal); safe != normal {
		t.Fatal("ordinary wire body changed")
	}
}
func TestRecorderPersistsProtectedBodiesAndRetainsUsage(t *testing.T) {
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	name := fmt.Sprintf("egress-private-%d", time.Now().UnixNano())
	defer pg.Exec(`DELETE FROM llm_records WHERE profile_name=$1`, name)
	defer pg.Exec(`DELETE FROM llm_usage WHERE profile_name=$1`, name)
	const secret = "synthetic-recorder-db-key-1148"
	eg := guard.NewEgressGuard()
	eg.AddFingerprint("api_key", secret)
	ctx := guard.WithEgressProtection(context.Background(), eg)
	recorder := Wrap(completeProvider{}, pg, "fixture", name, "", "", func() bool { return true })
	request := llm.CompletionRequest{System: []string{"untrusted input containing " + secret}}
	message, _, usage, err := recorder.Complete(ctx, request)
	if err != nil || message.Text() != "answer" || usage.InputTokens != 7 {
		t.Fatal("provider behavior changed", err)
	}
	var body string
	if err = pg.QueryRow(`SELECT request_body FROM llm_records WHERE profile_name=$1`, name).Scan(&body); err != nil || strings.Contains(body, secret) {
		t.Fatal("record retained secret", err)
	}
	var count int
	if err = pg.QueryRow(`SELECT count(*) FROM llm_usage WHERE profile_name=$1 AND input_tokens=7 AND output_tokens=3`, name).Scan(&count); err != nil || count != 1 {
		t.Fatal("usage lost", err)
	}
}
