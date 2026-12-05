package server

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/guard"
	"github.com/jackc/pgx/v5"
)

// secretVariants exists only during registration. EgressGuard retains hashes and
// lengths, never these values. Register raw values before common encodings.
func secretVariants(secret string) []string {
	if len(secret) < 8 {
		return nil
	}
	if len(secret) > 2048 {
		return []string{secret}
	}
	encoded, _ := json.Marshal(secret)
	values := []string{secret, hex.EncodeToString([]byte(secret)), base64.StdEncoding.EncodeToString([]byte(secret)), base64.RawStdEncoding.EncodeToString([]byte(secret)), base64.URLEncoding.EncodeToString([]byte(secret)), base64.RawURLEncoding.EncodeToString([]byte(secret)), url.QueryEscape(secret), url.PathEscape(secret)}
	if len(encoded) >= 2 {
		values = append(values, string(encoded[1:len(encoded)-1]))
	}
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}
func registerProtectedValue(eg *guard.EgressGuard, kind, secret string) int {
	rejected := 0
	for _, value := range secretVariants(secret) {
		if !eg.AddFingerprint(kind, value) {
			rejected++
		}
	}
	return rejected
}

// registerStartupSecretFingerprints runs before the environment scrub, using
// values already consumed by normal startup. It never reads keys from disk.
// Public callback addresses and service endpoints are deliberately excluded.
func (m *Manager) registerStartupSecretFingerprints(jwtKey []byte) {
	if m == nil || m.egress == nil {
		return
	}
	rejected := 0
	rejected += registerProtectedValue(m.egress, "jwt_key", string(jwtKey))
	for _, name := range []string{"OPENAI_SECRET_KEY", "OPENAI_PG_PASSWORD", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "OPENAI_LLM_API_KEY", "NVD_API_KEY", "AWS_ACCESS_KEY_ID", "AWS_ACCESS_KEY", "AWS_SECRET_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_SESSION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN", "OPENAI_ARCHIVE_S3_ACCESS_KEY_ID", "OPENAI_ARCHIVE_S3_SECRET_ACCESS_KEY", "OPENAI_ARCHIVE_S3_SESSION_TOKEN"} {
		rejected += registerProtectedValue(m.egress, "startup_secret", os.Getenv(name))
	}
	if dsn, _, err := db.DSN(); err == nil {
		if cfg, err := pgx.ParseConfig(dsn); err == nil {
			rejected += registerProtectedValue(m.egress, "pg_password", cfg.Password)
		}
	}
	if rejected > 0 {
		slog.Warn("[guard] some startup secret fingerprints exceeded inspection registration bounds", "rejected", rejected)
	}
}
func endpointPassword(value string) string {
	if u, err := url.Parse(value); err == nil && u.User != nil {
		password, _ := u.User.Password()
		return password
	}
	return ""
}
func secretHeaderValues(headers string) []string {
	values := []string{}
	for _, line := range strings.Split(headers, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		sensitive := key == "authorization" || key == "proxy-authorization" || key == "api-key" || strings.Contains(key, "api-key") || strings.Contains(key, "apikey") || strings.Contains(key, "auth-token") || strings.Contains(key, "access-token") || strings.Contains(key, "secret")
		if !sensitive {
			continue
		}
		values = append(values, value)
		if scheme, token, ok := strings.Cut(value, " "); ok && (strings.EqualFold(scheme, "bearer") || strings.EqualFold(scheme, "basic")) {
			values = append(values, strings.TrimSpace(token))
		}
	}
	return values
}

// refreshLLMSecretFingerprints is called after profile/configuration changes.
// All configured profiles, not only the active profile, may serve task chains.
func (s *Server) refreshLLMSecretFingerprints(cfg agent.Config) {
	if s == nil || s.m == nil || s.m.egress == nil {
		return
	}
	raw := []string{cfg.APIKey, endpointPassword(cfg.BaseURL), endpointPassword(cfg.Proxy)}
	raw = append(raw, secretHeaderValues(cfg.CustomHeaders)...)
	if s.m.pg != nil {
		if profiles, err := s.m.pg.ListProfiles(); err == nil {
			for _, profile := range profiles {
				if p, err := s.m.pg.ProfileByID(profile.ID); err == nil && p != nil {
					raw = append(raw, p.APIKey, endpointPassword(p.BaseURL), endpointPassword(p.Proxy))
					raw = append(raw, secretHeaderValues(p.CustomHeaders)...)
				}
			}
		}
	}
	// Preserve all raw keys first; optional encodings consume the remaining bounded
	// registry capacity. Empty/short values do not claim useful protection.
	values := []string{}
	seen := map[string]bool{}
	for _, value := range raw {
		if len(value) >= 8 && !seen[value] {
			values = append(values, value)
			seen[value] = true
		}
	}
	for _, value := range raw {
		for _, variant := range secretVariants(value) {
			if !seen[variant] {
				values = append(values, variant)
				seen[variant] = true
			}
		}
	}
	if rejected := s.m.egress.ReplaceKind("llm_secret", values); rejected > 0 {
		slog.Warn("[guard] some model secret fingerprints exceeded inspection registration bounds", "rejected", rejected)
	}
}

// configureTaskProtection shares one advisory counter between this task's
// worker and planner/main guards. It changes no target pin or intercept rule.
func (m *Manager) configureTaskProtection(t *Task) {
	if m == nil || t == nil {
		return
	}
	if t.Guard != nil {
		t.Guard.SetEgress(m.egress)
	}
	if t.TargetGuard != nil {
		t.TargetGuard.SetEgress(m.egress)
	}
	var mu sync.Mutex
	cached := guard.DefaultTarpitFetchBudget
	expires := time.Time{}
	budget := func() int {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(expires) {
			return cached
		}
		expires = time.Now().Add(time.Minute)
		if m.pg != nil {
			if value, _, err := m.pg.GetSetting("tarpit_fetch_budget"); err == nil {
				if n, err := strconv.Atoi(value); err == nil && n > 0 && n <= 100000 {
					cached = n
				} else {
					cached = guard.DefaultTarpitFetchBudget
				}
			}
		}
		return cached
	}
	tracker := guard.NewTarpitTracker(guard.TarpitConfig{TaskID: t.ID, Budget: budget, Hint: func(notice guard.TarpitNotice) {
		if notice.TaskID != t.ID || t.Store == nil {
			return
		}
		text := fmt.Sprintf("Advisory: %s reached %d WebFetch calls in this task (budget %d). Review for generated-link traps or low-value repetition and consider changing direction. This notice does not block fetches or change authorization.", notice.Host, notice.Count, notice.Budget)
		if _, err := t.Store.AddNode(db.KindHint, map[string]any{"text": text, "source": "fetch_budget", "host": notice.Host, "fetch_count": notice.Count, "budget": notice.Budget}, 0, "active", "platform", nil); err == nil {
			t.NotifyHint("platform", []string{text})
		}
	}})
	if t.Guard != nil {
		t.Guard.SetTarpitTracker(tracker)
	}
	if t.TargetGuard != nil {
		t.TargetGuard.SetTarpitTracker(tracker)
	}
}
