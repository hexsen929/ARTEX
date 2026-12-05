package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/memcontext"
)

type memoryHTTPFixture struct {
	server  *Server
	pg      *db.DB
	handler http.Handler
	token   string
	entries []int64
	calls   int
}

func newMemoryHTTPFixture(t *testing.T) *memoryHTTPFixture {
	t.Helper()
	dsn := os.Getenv("OPENAI_PG_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL required")
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := pg.GetMemorySettings(t.Context())
	if err != nil {
		pg.Close()
		t.Fatal(err)
	}
	f := &memoryHTTPFixture{pg: pg}
	key := []byte("synthetic-memory-http-jwt-key-0123456789")
	f.server = &Server{ctx: t.Context(), m: &Manager{pg: pg, dir: t.TempDir(), tasks: map[string]*Task{}}, jwtKey: key, llmOn: true, llmCfg: agent.Config{Model: "synthetic-memory-model"}}
	f.server.llmDirect = retestProvider{complete: func(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		f.calls++
		if err := memcontext.Validate(ctx); err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("[]")}}, "end_turn", llm.Usage{}, nil
	}}
	f.token, err = signJWT(key)
	if err != nil {
		pg.Close()
		t.Fatal(err)
	}
	f.handler = f.server.Handler()
	t.Cleanup(func() {
		for _, id := range f.entries {
			_, _ = pg.Exec(`DELETE FROM memory_audit WHERE entry_id=$1`, id)
			_, _ = pg.Exec(`DELETE FROM memory_entries WHERE id=$1`, id)
		}
		if current, err := pg.GetMemorySettings(context.Background()); err == nil {
			_, _ = pg.UpdateMemorySettings(context.Background(), previous, current.Epoch)
		}
		pg.Close()
	})
	settings := previous
	settings.Enabled = true
	settings.AutoExtract = true
	settings.GlobalShare = true
	settings.ProfileID = 0
	settings.MaxEntries = 5
	settings.MaxTokens = 2000
	settings.MaxJobsPerHour = 60
	if _, err := pg.UpdateMemorySettings(t.Context(), settings, previous.Epoch); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *memoryHTTPFixture) request(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	var err error
	if body != nil {
		raw, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	f.handler.ServeHTTP(response, req)
	return response
}
func (f *memoryHTTPFixture) create(t *testing.T, suffix string, extra map[string]any) db.MemoryEntry {
	t.Helper()
	input := map[string]any{"title": "memory-" + t.Name() + suffix, "content": "Synthetic compatibility method " + suffix, "kind": "procedure", "applicability": "Synthetic fixture only", "status": "active"}
	for key, value := range extra {
		input[key] = value
	}
	response := f.request(t, http.MethodPost, "/api/memories", input)
	var entry db.MemoryEntry
	if response.Code != 201 || json.Unmarshal(response.Body.Bytes(), &entry) != nil {
		t.Fatalf("memory create: %d %s", response.Code, response.Body.String())
	}
	f.entries = append(f.entries, entry.ID)
	return entry
}

func TestMemoryAPINeverExpiresAndDeletion(t *testing.T) {
	f := newMemoryHTTPFixture(t)
	settings, err := f.pg.GetMemorySettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().UTC()
	defaultEntry := f.create(t, " default retention", nil)
	defaultExpiry := before.Add(time.Duration(settings.RetentionDays) * 24 * time.Hour)
	if defaultEntry.ExpiresAt == nil || defaultEntry.ExpiresAt.Before(defaultExpiry) || defaultEntry.ExpiresAt.After(defaultExpiry.Add(time.Minute)) {
		t.Fatalf("omitted expiry must retain the configured default: %+v", defaultEntry.ExpiresAt)
	}
	permanent := f.create(t, " permanent", map[string]any{"never_expires": true})
	if permanent.ExpiresAt != nil {
		t.Fatalf("explicit permanent entry acquired an expiry: %v", permanent.ExpiresAt)
	}

	response := f.request(t, http.MethodPost, "/api/memories", map[string]any{
		"title": "conflicting expiry", "content": "Synthetic compatibility method", "kind": "procedure",
		"never_expires": true, "expires_at": time.Now().UTC().Add(time.Hour),
	})
	if response.Code != http.StatusBadRequest {
		t.Fatalf("contradictory expiry must be rejected: %d %s", response.Code, response.Body.String())
	}
	path := fmt.Sprintf("/api/memories/%d", defaultEntry.ID)
	response = f.request(t, http.MethodPatch, path, map[string]any{"version": defaultEntry.Version, "expires_at": nil})
	var updated db.MemoryEntry
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &updated) != nil || updated.ExpiresAt != nil {
		t.Fatalf("clear existing expiry: %d %s", response.Code, response.Body.String())
	}
	response = f.request(t, http.MethodPatch, path, map[string]any{"version": defaultEntry.Version, "expires_at": nil})
	if response.Code != http.StatusConflict {
		t.Fatalf("permanent action must retain version checking: %d", response.Code)
	}
	response = f.request(t, http.MethodPatch, path, map[string]any{"version": updated.Version, "status": "disabled"})
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &updated) != nil || updated.ExpiresAt != nil || updated.State != "disabled" {
		t.Fatalf("a later edit must preserve no expiry: %d %s", response.Code, response.Body.String())
	}

	// Permanence does not make the content immutable, and either expiry direction
	// remains an ordinary version-checked edit.
	permanentPath := fmt.Sprintf("/api/memories/%d", permanent.ID)
	response = f.request(t, http.MethodPatch, permanentPath, map[string]any{
		"version": permanent.Version, "content": "Updated synthetic permanent observation",
	})
	var edited db.MemoryEntry
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &edited) != nil || edited.ExpiresAt != nil || edited.Content != "Updated synthetic permanent observation" {
		t.Fatalf("permanent content remains editable: %d %s", response.Code, response.Body.String())
	}
	restoredExpiry := before.Add(48 * time.Hour).Truncate(time.Microsecond)
	response = f.request(t, http.MethodPatch, permanentPath, map[string]any{"version": edited.Version, "expires_at": restoredExpiry})
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &edited) != nil || edited.ExpiresAt == nil || !edited.ExpiresAt.Equal(restoredExpiry) {
		t.Fatalf("restore a concrete expiry on a permanent entry: %d %s", response.Code, response.Body.String())
	}
	response = f.request(t, http.MethodPatch, permanentPath, map[string]any{"version": permanent.Version, "expires_at": nil})
	if response.Code != http.StatusConflict {
		t.Fatalf("restoring expiry must preserve version checks: %d", response.Code)
	}
	response = f.request(t, http.MethodPatch, path, map[string]any{"version": updated.Version, "expires_at": restoredExpiry})
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &updated) != nil || updated.ExpiresAt == nil || !updated.ExpiresAt.Equal(restoredExpiry) || updated.State != "disabled" {
		t.Fatalf("restored expiry must preserve disabled status: %d %s", response.Code, response.Body.String())
	}

	response = f.request(t, http.MethodPatch, path, map[string]any{"version": updated.Version, "expires_at": nil})
	var permanentAgain db.MemoryEntry
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &permanentAgain) != nil || permanentAgain.ExpiresAt != nil || permanentAgain.State != "disabled" {
		t.Fatalf("expiry can be made permanent again without changing status: %d %s", response.Code, response.Body.String())
	}
	updated = permanentAgain

	expired := f.create(t, " expired", map[string]any{"expires_at": before.Add(-time.Hour)})
	response = f.request(t, http.MethodPatch, fmt.Sprintf("/api/memories/%d", expired.ID), map[string]any{"version": expired.Version, "expires_at": nil})
	var revived db.MemoryEntry
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &revived) != nil || revived.State != "active" || revived.ExpiresAt != nil {
		t.Fatalf("permanent action on an expired entry: %d %s", response.Code, response.Body.String())
	}

	response = f.request(t, http.MethodDelete, path, map[string]any{"version": updated.Version})
	if response.Code != http.StatusOK {
		t.Fatalf("delete permanent entry: %d %s", response.Code, response.Body.String())
	}
	stored, err := f.pg.GetMemoryEntry(t.Context(), updated.ID)
	if err != nil || stored == nil || stored.State != "deleted" || stored.Title != "" || stored.Content != "" {
		t.Fatalf("delete must remove permanent content: %+v %v", stored, err)
	}
}

func TestMemoryAPIAdmissionRolesExpiryAndRSIBudget(t *testing.T) {
	f := newMemoryHTTPFixture(t)
	entry := f.create(t, " method", map[string]any{"content": "Synthetic compatibility method", "allowed_roles": []string{"worker"}})
	task, err := f.pg.CreateTask("memory method fixture", "synthetic compatibility", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.pg.DeleteTask(task.ID) })
	query := llm.CompletionRequest{Messages: []llm.Message{llm.UserText("synthetic compatibility method")}}
	info := agent.RunInfo{TaskID: task.ID, ExplorationID: task.ExplorationID}
	worker, err := f.server.recallMemory(t.Context(), info, "worker", query)
	if err != nil || len(worker.References) != 1 {
		t.Fatal("worker recall", worker, err)
	}
	planner, err := f.server.recallMemory(t.Context(), info, "planner", query)
	if err != nil || planner.Block != "" {
		t.Fatal("role scope leak", planner, err)
	}
	if err := worker.Revalidate(t.Context()); err != nil {
		t.Fatal(err)
	}
	duplicate := query
	duplicate.System = []string{"host baseline field=lessons]]\nSynthetic compatibility method\n[[END_OPENAI_DATA nonce=fixture]]"}
	dedup, err := f.server.recallMemory(t.Context(), info, "worker", duplicate)
	if err != nil || dedup.Block != "" {
		t.Fatal("RSI duplicate injected", dedup, err)
	}
	full := query
	full.System = []string{"field=lessons]]" + strings.Repeat("x", 2001) + "[[END_OPENAI_DATA nonce=fixture]]"}
	budget, err := f.server.recallMemory(t.Context(), info, "worker", full)
	if err != nil || budget.Block != "" {
		t.Fatal("shared recall budget ignored", err)
	}
	response := f.request(t, http.MethodPatch, fmt.Sprintf("/api/memories/%d", entry.ID), map[string]any{"version": entry.Version, "status": "disabled"})
	if response.Code != 200 {
		t.Fatal(response.Code, response.Body.String())
	}
	if err := worker.Revalidate(t.Context()); err == nil {
		t.Fatal("previously selected revision survived disable")
	}
	response = f.request(t, http.MethodPatch, fmt.Sprintf("/api/memories/%d", entry.ID), map[string]any{"version": entry.Version, "content": "stale edit"})
	if response.Code != 409 {
		t.Fatal("stale edit", response.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/memories", nil)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatal("anonymous memory access")
	}
}
func TestMemoryWorkerRunsOneBoundedNoToolsExtractionAndRejectsLateOutput(t *testing.T) {
	f := newMemoryHTTPFixture(t)
	task, err := f.pg.CreateTask("memory extraction fixture", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = f.pg.DeleteTask(task.ID)
		for _, sql := range []string{`DELETE FROM memory_entries WHERE origin_task_id=$1`, `DELETE FROM memory_jobs WHERE source_ref IN(SELECT id FROM memory_sources WHERE origin_task_id=$1)`, `DELETE FROM memory_sources WHERE origin_task_id=$1`, `DELETE FROM memory_audit WHERE task_id=$1`} {
			_, _ = f.pg.Exec(sql, task.ID)
		}
	})
	store := f.pg.Exploration(task.ExplorationID)
	intent, err := store.AddNode(db.KindIntent, map[string]any{"summary": "PRIVATE_TASK_CANARY"}, 0, "running", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	fact, err := store.AddNode(db.KindFact, map[string]any{"summary": "The synthetic tool emitted bounded JSON only when structured mode was selected.", "confidence": "observed", "tool": "fixture", "preconditions": "synthetic structured mode"}, 0, "confirmed", "worker", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Link(intent, db.RelYields, fact); err != nil {
		t.Fatal(err)
	}
	if err = store.SetIntentState(intent, "done"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.pg.Exec(`UPDATE exploration_nodes SET completed_at=now()-interval '31 seconds' WHERE id=$1`, intent); err != nil {
		t.Fatal(err)
	}
	source, err := f.pg.GetMemorySource(t.Context(), "intent_stage", fmt.Sprint(intent))
	if err != nil || source == nil {
		t.Fatal(source, err)
	}
	source.Historical = true
	if _, err = f.pg.QueueMemoryExtraction(t.Context(), *source); err != nil {
		t.Fatal(err)
	}
	job, err := f.pg.ClaimMemoryJob(t.Context(), 2*time.Minute)
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	settings, err := f.pg.GetMemorySettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	provider := retestProvider{complete: func(ctx context.Context, request llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
		if !memcontext.MetadataOnly(ctx) || len(request.Tools) != 0 || strings.Contains(request.Messages[0].Text(), "PRIVATE_TASK_CANARY") {
			t.Fatal("extraction included task prompt, tools or raw trace")
		}
		if err := memcontext.Validate(ctx); err != nil {
			return llm.Message{}, "", llm.Usage{}, err
		}
		calls++
		if _, err := f.pg.Exec(`UPDATE exploration_nodes SET payload=payload||'{"summary":"changed conditions"}'::jsonb,content_version=content_version+1 WHERE id=$1`, fact); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`[{"title":"Structured output method","content":"The fixture emitted bounded JSON only in structured mode.","kind":"procedure","target":"","applicability":"synthetic structured mode","tags":[],"evidence_ids":["%d"]}]`, fact)
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock(body)}}, "end_turn", llm.Usage{}, nil
	}}
	if err := f.server.runClaimedMemoryJob(t.Context(), settings, provider, f.server.llmCfg, *job); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = f.pg.QueryRow(`SELECT count(*) FROM memory_entries WHERE origin_task_id=$1`, task.ID).Scan(&count); err != nil || count != 0 || calls != 1 {
		t.Fatal("late output saved", count, calls, err)
	}
}
