package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestCredentialInventoryAPIMasksPayloadAndRequiresExplicitTask(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	mux := http.NewServeMux()
	s.registerCredentialInventoryRoutes(mux)
	handler := s.requireAuth(mux)
	request := func(token, method, path string, input any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request("", http.MethodGet, "/api/credential-inventory?task_id=1", nil); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous inventory access", w.Code)
	}
	if w := request(token, http.MethodGet, "/api/credential-inventory", nil); w.Code != http.StatusBadRequest {
		t.Fatal("unscoped inventory access", w.Code)
	}
	first, err := s.m.CreateTask(prefix+" inventory", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	firstID, _ := strconv.ParseInt(first.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(firstID) })
	second, err := s.m.CreateTask(prefix+" second inventory", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	secondID, _ := strconv.ParseInt(second.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(secondID) })
	base := "/api/credential-inventory?task_id=" + first.ID
	input := map[string]any{"kind": "password", "domain": "fixture.invalid", "username": "fixture-hidden-user", "secret": "fixture-hidden-secret", "note": "fixture-hidden-note"}
	w := request(token, http.MethodPost, base, input)
	var item db.CapturedCredential
	if w.Code != http.StatusCreated || json.Unmarshal(w.Body.Bytes(), &item) != nil || item.ID == 0 {
		t.Fatal("create inventory", w.Code, w.Body.String())
	}
	checkRedacted := func(w *httptest.ResponseRecorder) {
		t.Helper()
		for _, secret := range []string{"fixture-hidden-user", "fixture-hidden-secret", "fixture-hidden-note", "enc:v1:"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatalf("inventory response disclosed %q", secret)
			}
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("inventory response was cacheable")
		}
	}
	checkRedacted(w)
	w = request(token, http.MethodGet, base, nil)
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	checkRedacted(w)
	itemPath := fmt.Sprintf("/api/credential-inventory/%d?task_id=%s", item.ID, first.ID)
	foreignPath := fmt.Sprintf("/api/credential-inventory/%d?task_id=%s", item.ID, second.ID)
	if w = request(token, http.MethodGet, foreignPath, nil); w.Code != http.StatusNotFound {
		t.Fatal("foreign inventory read", w.Code, w.Body.String())
	}
	if w = request(token, http.MethodDelete, foreignPath, nil); w.Code != http.StatusNotFound {
		t.Fatal("foreign inventory delete", w.Code, w.Body.String())
	}
	verification := fmt.Sprintf("/api/credential-inventory/%d/verification?task_id=%s", item.ID, first.ID)
	if w = request(token, http.MethodPost, verification, map[string]any{}); w.Code != http.StatusBadRequest {
		t.Fatal("implicit verification accepted", w.Code)
	}
	if w = request(token, http.MethodPost, verification, map[string]any{"verified": true}); w.Code != http.StatusOK {
		t.Fatal("manual verification", w.Code, w.Body.String())
	}
	w = request(token, http.MethodPatch, itemPath, map[string]any{"verified": true})
	if w.Code != http.StatusBadRequest {
		t.Fatal("verification could bypass its manual endpoint", w.Code)
	}
	w = request(token, http.MethodPost, "/api/credential-inventory/reuse-plan?task_id="+first.ID, map[string]any{"domain": "fixture.invalid"})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"actions_taken":0`) || !strings.Contains(w.Body.String(), `"score":65`) {
		t.Fatal("metadata-only plan", w.Code, w.Body.String())
	}
	checkRedacted(w)
	s.engine.deleting.Store(first.ID, true)
	t.Cleanup(func() { s.engine.deleting.Delete(first.ID) })
	if blocked := request(token, http.MethodGet, base, nil); blocked.Code != http.StatusConflict {
		t.Fatal("deletion fence admitted inventory read", blocked.Code, blocked.Body.String())
	}
	if blocked := request(token, http.MethodPost, base, input); blocked.Code != http.StatusConflict {
		t.Fatal("deletion fence admitted inventory write", blocked.Code, blocked.Body.String())
	}
	s.engine.deleting.Delete(first.ID)
	if _, err := s.m.pg.Exec(`UPDATE tasks SET deleted_at=now() WHERE id=$1`, firstID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.m.pg.Exec(`UPDATE tasks SET deleted_at=NULL WHERE id=$1`, firstID) })
	if w = request(token, http.MethodGet, base, nil); w.Code != http.StatusNotFound {
		t.Fatal("deleted-task inventory access", w.Code)
	}
}

func TestCredentialInventoryRequestAndPaginationValidation(t *testing.T) {
	for _, body := range []string{`{"domain":"fixture.invalid","unexpected":"value"}`, `{"domain":"fixture.invalid"} {}`, `not-json`} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/credential-inventory", strings.NewReader(body))
		var input db.CapturedCredentialInput
		if decodeCredentialInventory(w, r, &input) || w.Code != http.StatusBadRequest {
			t.Fatal("malformed inventory input accepted", body, w.Code)
		}
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?offset=-1", "?offset=1&offset=2"} {
		r := httptest.NewRequest(http.MethodGet, "/api/credential-inventory"+query, nil)
		if _, _, err := credentialInventoryPagination(r); err == nil {
			t.Fatal("invalid inventory pagination accepted", query)
		}
	}
}
