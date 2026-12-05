package server

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/guard"
)

func TestSecretVariantRegistrationKeepsOnlyFingerprints(t *testing.T) {
	const secret = "synthetic-platform-key-0384"
	eg := guard.NewEgressGuard()
	if rejected := registerProtectedValue(eg, "api_key", secret); rejected != 0 {
		t.Fatal(rejected)
	}
	for _, text := range []string{secret, hex.EncodeToString([]byte(secret)), base64.StdEncoding.EncodeToString([]byte(secret))} {
		if result := eg.InspectText(context.Background(), "prefix:"+text+":suffix"); !result.Matched {
			t.Fatal("variant not protected")
		}
	}
	if len(secretVariants("short")) != 0 {
		t.Fatal("short values registered")
	}
	if values := secretVariants(strings.Repeat("q", 4096)); len(values) != 1 {
		t.Fatal("oversized secret expanded")
	}
}
func TestSecretHeaderSelectionDoesNotProtectOrdinaryContentTypes(t *testing.T) {
	headers := "Content-Type: application/json\nUser-Agent: harmless-browser\nAuthorization: Bearer synthetic-bearer-key-2292\nX-API-Key: synthetic-header-key-0384"
	values := secretHeaderValues(headers)
	joined := strings.Join(values, "|")
	if strings.Contains(joined, "application/json") || strings.Contains(joined, "harmless-browser") || !strings.Contains(joined, "synthetic-bearer-key-2292") || !strings.Contains(joined, "synthetic-header-key-0384") {
		t.Fatal("incorrect header selection")
	}
}
func TestStartupFingerprintRegistrationUsesResolvedDSNPasswordWithoutConnecting(t *testing.T) {
	for _, key := range secretEnv {
		t.Setenv(key, "")
	}
	t.Setenv("OPENAI_PG_DSN", `host=127.0.0.1 user=fixture dbname=fixture password='synthetic database password'`)
	t.Setenv("NVD_API_KEY", "synthetic-nvd-platform-key-2292")
	eg := guard.NewEgressGuard()
	m := &Manager{egress: eg}
	m.registerStartupSecretFingerprints([]byte("synthetic-jwt-platform-key-9941"))
	for _, value := range []string{"synthetic database password", "synthetic-nvd-platform-key-2292", "synthetic-jwt-platform-key-9941"} {
		if r := eg.InspectText(context.Background(), "prefix:"+value); !r.Matched {
			t.Fatal("startup value not registered")
		}
	}
}
func TestLLMFingerprintRefreshRotatesOnlyModelSecrets(t *testing.T) {
	eg := guard.NewEgressGuard()
	eg.AddFingerprint("jwt_key", "synthetic-stable-jwt-key-1483")
	s := &Server{m: &Manager{egress: eg}}
	s.refreshLLMSecretFingerprints(agent.Config{APIKey: "synthetic-model-key-before", Proxy: (&url.URL{Scheme: "https", Host: "proxy.invalid", User: url.UserPassword("fixture", "synthetic-proxy-password")}).String(), CustomHeaders: "Content-Type: application/json\nX-API-Key: synthetic-custom-header"})
	for _, value := range []string{"synthetic-model-key-before", "synthetic-proxy-password", "synthetic-custom-header"} {
		raw, _ := json.Marshal(map[string]string{"value": value})
		if r := eg.InspectJSON(context.Background(), raw); !r.Matched {
			t.Fatal("model secret not registered")
		}
	}
	s.refreshLLMSecretFingerprints(agent.Config{APIKey: "synthetic-model-key-after"})
	if eg.InspectText(context.Background(), "synthetic-model-key-before").Matched {
		t.Fatal("obsolete model fingerprint retained")
	}
	if !eg.InspectText(context.Background(), "synthetic-stable-jwt-key-1483").Matched {
		t.Fatal("unrelated fingerprint removed")
	}
	if eg.InspectText(context.Background(), "application/json").Matched {
		t.Fatal("ordinary content type blocked")
	}
}
