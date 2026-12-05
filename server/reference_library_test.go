package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/docrefs"
)

func referenceTestServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	s, token, prefix := pocTestServer(t)
	old, err := s.m.pg.ReferenceConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		current, err := s.m.pg.ReferenceConfig(context.Background())
		if err == nil {
			old.Epoch = current.Epoch
			_, _ = s.m.pg.SaveReferenceConfig(context.Background(), old, &old.APIKey)
		}
		_, _ = s.m.pg.Exec(`DELETE FROM reference_docs WHERE title LIKE $1`, prefix+"%")
	})
	return s, token, prefix
}
func TestReferenceAPIUploadVersionsAndScopedTools(t *testing.T) {
	s, token, prefix := referenceTestServer(t)
	if code, _ := pocRequest(t, s, "", http.MethodGet, "/api/references", nil); code != 401 {
		t.Fatal("unauthenticated access", code)
	}
	a, err := s.m.CreateTask(prefix+" task A", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.m.CreateTask(prefix+" task B", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	aid, _ := strconv.ParseInt(a.ID, 10, 64)
	bid, _ := strconv.ParseInt(b.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(aid); _ = s.m.pg.DeleteTask(bid) })
	docs := []*docrefs.Document{}
	for _, scope := range []int64{0, aid, bid} {
		doc, err := s.m.pg.SaveReferenceDocument(t.Context(), docrefs.Document{TaskID: scope, Title: prefix + fmt.Sprint(scope), Content: "REFERENCE_API_SCOPE fixture"})
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, doc)
	}
	code, out := pocRequest(t, s, token, http.MethodPost, "/api/references/search", map[string]any{"task_id": aid, "query": "REFERENCE_API_SCOPE", "top_k": 8})
	raw, _ := json.Marshal(out)
	if code != 200 || strings.Contains(string(raw), fmt.Sprintf(`"doc_id":%d,`, docs[2].ID)) {
		t.Fatal("API task scope", code, out)
	}
	ctx := agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: aid})
	boundTools, _, cleanup := agent.AugmentTools(ctx, "worker", nil)
	defer cleanup()
	get := workflowTool(t, boundTools, "reference_get")
	input, _ := json.Marshal(map[string]any{"id": docs[2].ID, "task_id": bid})
	result, err := get.Call(ctx, input, nil)
	if err != nil || !result.IsError {
		t.Fatal("foreign document accessible", result.Flatten(), err)
	}
	input, _ = json.Marshal(map[string]any{"id": docs[0].ID})
	result, err = get.Call(ctx, input, nil)
	if err != nil || result.IsError {
		t.Fatal("global unavailable", result.Flatten(), err)
	}
	binding, err := s.m.pg.GetTool("reference_get")
	if err != nil || binding == nil {
		t.Fatal("native reference binding missing", err)
	}
	if _, err = s.m.pg.Exec(`UPDATE tools SET enabled=false WHERE key='reference_get'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`UPDATE tools SET enabled=$1 WHERE key='reference_get'`, binding.Enabled) })
	filtered, _, closeFiltered := agent.AugmentTools(ctx, "worker", nil)
	closeFiltered()
	for _, tool := range filtered {
		if tool.Name() == "reference_get" {
			t.Fatal("disabled reference tool remained visible")
		}
	}
	stale := *docs[1]
	docs[1].Content = "changed reference text"
	saved, err := s.m.pg.SaveReferenceDocument(t.Context(), *docs[1])
	if err != nil {
		t.Fatal(err)
	}
	code, out = pocRequest(t, s, token, http.MethodPut, fmt.Sprintf("/api/references/%d", saved.ID), stale)
	if code != 409 {
		t.Fatal("stale API write", code, out)
	}
	code, out = pocRequest(t, s, token, http.MethodDelete, fmt.Sprintf("/api/references/%d?version=%d", saved.ID, stale.Version), nil)
	if code != 409 {
		t.Fatal("stale API deletion", code, out)
	}
	// A valid text body with JSON escaping must fit the actual text limit, not an accidental raw-JSON cap.
	escaped := docrefs.Document{Title: prefix + " escaped", Content: strings.Repeat("x\x01", 50000)}
	code, out = pocRequest(t, s, token, http.MethodPost, "/api/references", escaped)
	if code != 200 {
		t.Fatal("valid escaped body rejected", code, out)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", "fixture.txt")
	if err != nil {
		t.Fatal(err)
	}
	file.Write([]byte("literal reference fixture"))
	writer.WriteField("title", prefix+" upload")
	writer.WriteField("task_id", a.ID)
	writer.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/references/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "literal reference fixture") {
		t.Fatal(rec.Code, rec.Body.String())
	}
}
func TestReferenceEmbeddingUsesNativeEndpointGuard(t *testing.T) {
	s, _, _ := referenceTestServer(t)
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 0, "embedding": []float32{1, 0}}}})
	}))
	defer endpoint.Close()
	cfg := docrefs.Config{Enabled: true, BaseURL: endpoint.URL, Model: "fixture", Dimension: 2}
	t.Setenv(LLMPrivateEndpointsEnv, "")
	if _, err := s.referenceEmbed(t.Context(), cfg, []string{"fixture"}); err == nil || calls.Load() != 0 {
		t.Fatal("native private endpoint guard bypassed", err)
	}
	t.Setenv(LLMPrivateEndpointsEnv, endpoint.Listener.Addr().String())
	if _, err := s.referenceEmbed(t.Context(), cfg, []string{"fixture"}); err != nil || calls.Load() != 1 {
		t.Fatal("explicit native endpoint allowance ignored", err)
	}
	if _, err := s.referenceSearch(t.Context(), 987654321, "fixture", 5); err == nil || calls.Load() != 1 {
		t.Fatal("missing task reached embedding endpoint", err)
	}
}
func TestReferenceSemanticIndexAndFallback(t *testing.T) {
	s, token, prefix := referenceTestServer(t)
	ready, err := s.m.pg.EnsureReferenceVectors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !ready {
		if os.Getenv("OPENAI_REQUIRE_PGVECTOR") == "1" {
			t.Fatal("required vector fixture missing")
		}
		t.Skip("optional pgvector not installed")
	}
	var fail atomic.Bool
	var calls atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer synthetic-reference-key" {
			t.Error("wrong embedding credential")
		}
		if fail.Load() {
			http.Error(w, "synthetic failure", 503)
			return
		}
		var input struct {
			Input []string `json:"input"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil {
			http.Error(w, "bad", 400)
			return
		}
		data := []any{}
		for i := range input.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float32{1, 0}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer endpoint.Close()
	t.Setenv(LLMPrivateEndpointsEnv, endpoint.Listener.Addr().String())
	c, err := s.m.pg.ReferenceConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	c.Enabled = true
	c.BaseURL = endpoint.URL
	c.Model = "fixture"
	c.Dimension = 2
	key := "synthetic-reference-key"
	c, err = s.m.pg.SaveReferenceConfig(t.Context(), c, &key)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := s.m.pg.SaveReferenceDocument(t.Context(), docrefs.Document{Title: prefix + " vectors", Content: "REFERENCE_SEMANTIC_FIXTURE evidence"})
	if err != nil {
		t.Fatal(err)
	}
	code, out := pocRequest(t, s, token, http.MethodPost, fmt.Sprintf("/api/references/%d/index", doc.ID), map[string]any{"version": doc.Version, "epoch": c.Epoch})
	if code != 200 || out["indexed"] != true {
		t.Fatal(code, out)
	}
	result, err := s.referenceSearch(t.Context(), 0, "unrelated semantic query", 5)
	if err != nil || result.Mode != "semantic" || len(result.Hits) == 0 || result.Hits[0].DocID != doc.ID {
		t.Fatal(result, err)
	}
	fail.Store(true)
	result, err = s.referenceSearch(t.Context(), 0, "REFERENCE_SEMANTIC_FIXTURE", 5)
	if err != nil || result.Mode != "keyword" || len(result.Hits) == 0 {
		t.Fatal("keyword fallback failed", result, err)
	}
	code, out = pocRequest(t, s, token, http.MethodGet, "/api/references/config", nil)
	raw, _ := json.Marshal(out)
	if code != 200 || strings.Contains(string(raw), key) {
		t.Fatal("API leaked credential", code, out)
	}
	doc.Content = "updated evidence"
	if _, err = s.m.pg.SaveReferenceDocument(t.Context(), *doc); err != nil {
		t.Fatal(err)
	}
	code, out = pocRequest(t, s, token, http.MethodPost, fmt.Sprintf("/api/references/%d/index", doc.ID), map[string]any{"version": doc.Version, "epoch": c.Epoch})
	if code != 409 {
		t.Fatal("stale index allowed", code, out)
	}
}
func referencePDFFixture() []byte {
	objects := []string{`<< /Type /Catalog /Pages 2 0 R >>`, `<< /Type /Pages /Kids [3 0 R] /Count 1 >>`, `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 200] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>`, "", `<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>`}
	stream := "BT /F1 12 Tf 20 100 Td (Reference PDF fixture) Tj ET\n"
	objects[3] = fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}
func TestReferenceNativePDFExtraction(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		if os.Getenv("OPENAI_REQUIRE_POPPLER") == "1" {
			t.Fatal(err)
		}
		t.Skip("optional Poppler converter missing")
	}
	s, _, _ := referenceTestServer(t)
	text, err := docrefs.Extract(t.Context(), "fixture.pdf", referencePDFFixture(), s.referencePDF)
	if err != nil || !strings.Contains(text, "Reference PDF fixture") {
		t.Fatal(text, err)
	}
	out := &referencePDFOutput{}
	if _, err = out.Write(bytes.Repeat([]byte("x"), docrefs.MaxText+1)); err == nil || !out.overflow || out.Len() > docrefs.MaxText {
		t.Fatal("PDF output cap", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = docrefs.Extract(ctx, "fixture.pdf", referencePDFFixture(), s.referencePDF); err == nil {
		t.Fatal("canceled PDF converted")
	}
}
