package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/hexsen929/openai/db"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func reportPortRequest(t *testing.T, s *Server, token, method, path string, value any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(value)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func TestFindingReportsTemplateAPIAndNativeEvidenceSemantics(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	tool, err := s.m.pg.GetTool("report_finding")
	if err != nil || tool == nil || !bytes.Contains(tool.Schema, []byte(`"reproduction"`)) {
		t.Fatal("native report tool schema lost saved steps", err)
	}
	if w := reportPortRequest(t, s, "", http.MethodGet, "/api/report-templates", nil); w.Code != 401 {
		t.Fatal("anonymous template access", w.Code)
	}
	w := reportPortRequest(t, s, token, http.MethodPost, "/api/report-templates", map[string]any{"name": prefix, "title": "Saved report fixture", "client": "Synthetic client"})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var template struct {
		ID      int64 `json:"id"`
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &template); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`DELETE FROM report_templates WHERE id=$1`, template.ID) })
	task, err := s.m.CreateTask(prefix, "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM finding_cases WHERE task_id=$1`, tid)
		_, _ = s.m.pg.DeleteFindingsByTask(tid)
		_ = s.m.pg.DeleteTask(tid)
	})
	fid, err := s.m.pg.AddFinding(tid, 0, "fixture", "Saved observation", "low", "synthetic summary", "saved observation", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/exploration/findings/%d/reproduction", fid)
	if w = reportPortRequest(t, s, "", http.MethodPut, path, nil); w.Code != 401 {
		t.Fatal("anonymous step edit", w.Code)
	}
	f, err := s.m.pg.GetFinding(fid)
	if err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"evidence_version": f.EvidenceVersion, "reproduction": map[string]any{"entry_point": "fixture.invalid/observed", "steps": []map[string]any{{"title": "Observed fixture", "request": "GET /saved-only", "response": "synthetic response"}}}}
	w = reportPortRequest(t, s, token, http.MethodPut, path, input)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = reportPortRequest(t, s, token, http.MethodPut, path, input); w.Code != 409 {
		t.Fatal("stale step edit", w.Code)
	}
	f, err = s.m.pg.GetFinding(fid)
	if err != nil || f.VerificationStatus != db.VerificationUnverified || f.PoELevel != 0 {
		t.Fatal("saved steps changed native verification", f, err)
	}
	export := fmt.Sprintf("/api/exploration/findings/export?format=docx&scope=selected&ids=%d&template_id=%d&template_version=%d", fid, template.ID, template.Version)
	w = reportPortRequest(t, s, token, http.MethodGet, export, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	part, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(part)
	part.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Saved report fixture", "Synthetic client", "GET /saved-only", "Unverified"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("export lost %q", want)
		}
	}
	w = reportPortRequest(t, s, token, http.MethodGet, export+"0", nil)
	if w.Code != 409 || w.Header().Get("Content-Disposition") != "" {
		t.Fatal("stale template became a download", w.Code, w.Header())
	}
}
func TestFindingCasesAPIGroupingDoesNotReplaceNativeVerdicts(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	task, err := s.m.CreateTask(prefix, "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM finding_cases WHERE task_id=$1`, tid)
		_, _ = s.m.pg.DeleteFindingsByTask(tid)
		_ = s.m.pg.DeleteTask(tid)
	})
	ids := []int64{}
	for range 2 {
		fid, err := s.m.pg.AddFinding(tid, 0, "fixture", "Observed fixture", "low", "synthetic", "observed output", "fixture", nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, fid)
	}
	merge := map[string]any{"task_id": task.ID, "finding_ids": ids, "title": "Fixture group", "reason": "same observed handler"}
	if w := reportPortRequest(t, s, "", http.MethodPost, "/api/finding-cases/merge", merge); w.Code != 401 {
		t.Fatal("anonymous merge", w.Code)
	}
	w := reportPortRequest(t, s, token, http.MethodPost, "/api/finding-cases/merge?context_task=999999999", merge)
	if w.Code != 403 {
		t.Fatal("inherited context mutation", w.Code)
	}
	suggestion := reportPortRequest(t, s, token, http.MethodPost, "/api/finding-cases/suggestions", merge)
	if suggestion.Code != 200 {
		t.Fatal(suggestion.Code, suggestion.Body.String())
	}
	var suggested map[string]string
	if err = json.Unmarshal(suggestion.Body.Bytes(), &suggested); err != nil {
		t.Fatal(err)
	}
	resolved := reportPortRequest(t, s, token, http.MethodPost, "/api/finding-cases/suggestions/"+suggested["suggestion_id"]+"/resolve", map[string]any{"accept": true})
	if resolved.Code != 200 {
		t.Fatal(resolved.Code, resolved.Body.String())
	}
	w = reportPortRequest(t, s, token, http.MethodPost, "/api/finding-cases/merge", merge)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var out map[string]string
	if err = json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	cid, _ := strconv.ParseInt(out["case_id"], 10, 64)
	c, err := s.m.pg.GetFindingCase(cid)
	if err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, http.MethodGet, fmt.Sprintf("/api/finding-cases/%d/export?format=docx&version=%d", cid, c.Version), nil)
	if w.Code != 200 || !bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, id := range ids {
		f, err := s.m.pg.GetFinding(id)
		if err != nil || f.VerificationStatus != db.VerificationUnverified || f.PoELevel != 0 || f.Severity != "low" {
			t.Fatal("group mutated native finding", f, err)
		}
	}
	if _, err = s.m.pg.Exec(`UPDATE findings SET evidence='new saved observation' WHERE id=$1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, http.MethodGet, fmt.Sprintf("/api/finding-cases/%d/export?format=docx&version=%d", cid, c.Version), nil)
	if w.Code != 409 || w.Header().Get("Content-Disposition") != "" {
		t.Fatal("stale case export accepted", w.Code)
	}
}
