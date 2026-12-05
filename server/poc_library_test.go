package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/kb"
)

func pocTestServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if m.pg == nil {
		m.Close()
		t.Fatal("PostgreSQL required for POC integration test")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	t.Cleanup(func() { stopTestServer(t, s, cancel); m.Close() })
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("pocapi%d", time.Now().UnixNano())
	t.Cleanup(func() { _, _ = m.pg.Exec(`DELETE FROM kb_entries WHERE code LIKE $1`, prefix+"%") })
	old, err := m.pg.KBConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.pg.SaveKBConfig(context.Background(), old) })
	if err = m.pg.SaveKBConfig(ctx, kb.Config{}); err != nil {
		t.Fatal(err)
	}
	return s, token, prefix
}
func pocRequest(t *testing.T, s *Server, token, method, path string, value any) (int, map[string]any) {
	t.Helper()
	body := ""
	if value != nil {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		body = string(raw)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid API JSON: %d %s", rec.Code, rec.Body.String())
	}
	return rec.Code, out
}
func TestPOCLibraryAPIAuthenticationCRUDAndImport(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	if code, _ := pocRequest(t, s, "", http.MethodGet, "/api/kb/status", nil); code != 401 {
		t.Fatal("anonymous library access", code)
	}
	entry := kb.Entry{Code: prefix, Title: prefix + " alpha", Category: "protocol", Content: "synthetic reference only", Polarity: "context"}
	code, out := pocRequest(t, s, token, http.MethodPost, "/api/kb/entry", entry)
	if code != 200 || out["created"] != true {
		t.Fatal(code, out)
	}
	code, out = pocRequest(t, s, token, http.MethodGet, "/api/kb/search?q="+url.QueryEscape(prefix)+"&verified=false", nil)
	raw, _ := json.Marshal(out)
	if code != 200 || strings.Contains(string(raw), "synthetic reference only") || !strings.Contains(string(raw), prefix) {
		t.Fatal(code, string(raw))
	}
	code, out = pocRequest(t, s, token, http.MethodGet, "/api/kb/entry?code="+prefix, nil)
	if code != 200 || out["content"] != entry.Content {
		t.Fatal(code, out)
	}
	entry.Title = "edited reference"
	code, out = pocRequest(t, s, token, http.MethodPost, "/api/kb/entry", entry)
	if code != 200 || out["created"] != false {
		t.Fatal(code, out)
	}
	entry.Title = "import must not overwrite"
	code, out = pocRequest(t, s, token, http.MethodPost, "/api/kb/import", map[string]any{"entries": []kb.Entry{entry}})
	if code != 200 || out["imported"] != float64(0) {
		t.Fatal(code, out)
	}
	code, out = pocRequest(t, s, token, http.MethodGet, "/api/kb/entry?code="+prefix, nil)
	if out["title"] != "edited reference" {
		t.Fatal(code, out)
	}
	code, share := pocRequest(t, s, token, http.MethodPost, "/api/kb/share-tokens", map[string]any{"name": "fixture read-only", "ttl_minutes": 5})
	if code != http.StatusCreated {
		t.Fatal(code, share)
	}
	id := share["item"].(map[string]any)["id"].(string)
	shareToken := share["token"].(string)
	read := httptest.NewRequest(http.MethodGet, "/api/kb/export", nil)
	read.Header.Set("X-OpenAI-KB-Token", shareToken)
	readResult := httptest.NewRecorder()
	s.Handler().ServeHTTP(readResult, read)
	if readResult.Code != http.StatusOK || !strings.Contains(readResult.Body.String(), "edited reference") {
		t.Fatal("scoped share export", readResult.Code, readResult.Body.String())
	}
	readOther := httptest.NewRequest(http.MethodGet, "/api/kb/status", nil)
	readOther.Header.Set("X-OpenAI-KB-Token", shareToken)
	otherResult := httptest.NewRecorder()
	s.Handler().ServeHTTP(otherResult, readOther)
	if otherResult.Code != http.StatusUnauthorized {
		t.Fatal("share token authorized another API route", otherResult.Code)
	}
	if code, _ = pocRequest(t, s, token, http.MethodPost, "/api/kb/share-tokens/"+id+"/revoke", map[string]any{}); code != http.StatusOK {
		t.Fatal("revoke share token", code)
	}
	revoked := httptest.NewRecorder()
	s.Handler().ServeHTTP(revoked, read)
	if revoked.Code != http.StatusUnauthorized {
		t.Fatal("revoked token remained usable", revoked.Code)
	}
	if code, _ = pocRequest(t, s, token, http.MethodGet, "/api/kb/search?verified=invalid", nil); code != 400 {
		t.Fatal(code)
	}
	code, out = pocRequest(t, s, token, http.MethodDelete, "/api/kb/entry?code="+prefix, nil)
	if code != 200 || out["deleted"] != float64(1) {
		t.Fatal(code, out)
	}
	if code, _ = pocRequest(t, s, token, http.MethodGet, "/api/kb/entry?code="+prefix, nil); code != 404 {
		t.Fatal(code)
	}
}
func TestPOCLibraryNativeToolsAndPreflightRespectBindings(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	ctx := context.Background()
	task, err := s.m.CreateTask(prefix+" alpha", "alpha", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _, _ = s.m.pg.DeleteFindingsByTask(id); _ = s.m.pg.DeleteTask(id) })
	entry := kb.Entry{Code: prefix, Title: prefix + " alpha", Category: "protocol", Content: "synthetic reference", Polarity: "context"}
	if _, _, err = s.m.pg.KBPut(ctx, entry); err != nil {
		t.Fatal(err)
	}
	callCtx := agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id})
	tools, def, cleanup := agent.AugmentTools(callCtx, "worker", nil)
	cleanup()
	if def.POCReferences != "" {
		t.Fatal("preflight changed the base default")
	}
	get := workflowTool(t, tools, "kb_get")
	raw, _ := json.Marshal(map[string]any{"key": prefix})
	result, err := get.Call(callCtx, raw, nil)
	if err != nil || result.IsError || !strings.Contains(result.Flatten(), "synthetic reference") {
		t.Fatal(result.Flatten(), err)
	}
	got, err := s.m.pg.KBGet(ctx, prefix, false, "")
	if err != nil || got.HitCount != 1 {
		t.Fatal(got, err)
	}
	code, out := pocRequest(t, s, token, http.MethodPut, "/api/kb/config", map[string]bool{"preflight": true})
	if code != 200 || out["preflight"] != true || out["backfill"] != false {
		t.Fatal(code, out)
	}
	_, def, cleanup = agent.AugmentTools(callCtx, "worker", nil)
	cleanup()
	if !strings.Contains(def.POCReferences, prefix) {
		t.Fatal("bound worker did not receive references", def.POCReferences)
	}
	row, err := s.m.pg.GetTool("kb_get")
	if err != nil || row == nil {
		t.Fatal(err)
	}
	if _, err = s.m.pg.Exec(`UPDATE tools SET enabled=false WHERE key='kb_get'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`UPDATE tools SET enabled=$1 WHERE key='kb_get'`, row.Enabled) })
	_, def, cleanup = agent.AugmentTools(callCtx, "worker", nil)
	cleanup()
	if def.POCReferences != "" {
		t.Fatal("reference leaked after read tool disabled")
	}
}
func TestPOCLibraryAgentAddAndSourceTaskIsolation(t *testing.T) {
	s, _, prefix := pocTestServer(t)
	ctx := context.Background()
	task, err := s.m.CreateTask(prefix, "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM kb_entries WHERE code LIKE $1`, prefix+"%")
		_, _ = s.m.pg.DeleteFindingsByTask(id)
		_ = s.m.pg.DeleteTask(id)
	})
	finding, err := s.m.pg.AddFinding(id, 0, "protocol", "fixture source", "low", "fixture summary", "fixture evidence", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.m.pg.Exec(`UPDATE findings SET verification_status='verified',status='confirmed',evidence_version=3 WHERE id=$1`, finding); err != nil {
		t.Fatal(err)
	}
	var add actool.CoreTool
	for _, tool := range s.pocLibraryTools() {
		if tool.Name() == "kb_add" {
			add = tool
		}
	}
	entry := kb.Entry{Code: prefix, Title: "fixture reference", Category: "protocol", Content: "fixture body", Manual: true, Verified: true, VerifiedNote: "fixture evidence", SourceFindingID: finding, SourceEvidenceVersion: 3}
	toolInput := map[string]any{"code": entry.Code, "title": entry.Title, "category": entry.Category, "content": entry.Content, "manual": true, "verified": true, "verified_note": entry.VerifiedNote, "source_finding_id": finding, "source_evidence_version": 3}
	raw, _ := json.Marshal(toolInput)
	result, err := add.Call(agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id + 100000}), raw, nil)
	if err != nil || !result.IsError {
		t.Fatal("cross-task source accepted", result.Flatten(), err)
	}
	result, err = add.Call(agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id}), raw, nil)
	if err != nil || result.IsError {
		t.Fatal(result.Flatten(), err)
	}
	toolInput["title"] = "must preserve existing code"
	raw, _ = json.Marshal(toolInput)
	if result, err = add.Call(agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id}), raw, nil); err != nil || result.IsError {
		t.Fatal(result.Flatten(), err)
	}
	got, err := s.m.pg.KBGet(ctx, prefix, false, "")
	if err != nil || got.Title != "fixture reference" {
		t.Fatal(got, err)
	}
}
