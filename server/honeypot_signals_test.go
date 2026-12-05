package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/honeydetect"
)

func TestHoneypotSignalRoutesAreReadOnlyAuthenticatedAndTaskScoped(t *testing.T) {
	s, token, _ := pocTestServer(t)
	task, err := s.m.pg.CreateTask("synthetic signals", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteTask(task.ID)
	other, err := s.m.pg.CreateTask("other synthetic signals", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteTask(other.ID)
	id, err := s.m.pg.Assets().UpsertHTTPService(db.UpsertHTTPServiceReq{URL: fmt.Sprintf("https://signal-api-%d.invalid/", time.Now().UnixNano()), TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.Exec(`DELETE FROM assets WHERE id=$1`, id)
	body := "My Resource/ DO_NOT_PERSIST_BODY_FIXTURE"
	if err := s.m.pg.Assets().SaveHoneypotAssessment(t.Context(), id, "agent_reported", honeydetect.Evaluate(honeydetect.ServiceView{Body: &body})); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/tasks/%d/honeypot-signals", task.ID)
	if w := reportPortRequest(t, s, "", http.MethodGet, path, nil); w.Code != http.StatusUnauthorized {
		t.Fatal("anonymous signal access", w.Code)
	}
	w := reportPortRequest(t, s, token, http.MethodGet, path, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"suspected"`) || strings.Contains(w.Body.String(), "DO_NOT_PERSIST_BODY_FIXTURE") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = reportPortRequest(t, s, token, http.MethodGet, fmt.Sprintf("/api/tasks/%d/honeypot-signals", other.ID), nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"status":"suspected"`) {
		t.Fatal("other task received observation", w.Code, w.Body.String())
	}
	for _, path := range []string{fmt.Sprintf("/api/assets/%d/honeypot-signals", id), fmt.Sprintf("/api/assets/honeypot-signals?ids=%d", id)} {
		w = reportPortRequest(t, s, token, http.MethodGet, path, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"source":"agent_reported"`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w = reportPortRequest(t, s, token, http.MethodGet, "/api/assets/honeypot-signals?ids=bad", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatal("invalid ids accepted", w.Code)
	}
	w = reportPortRequest(t, s, token, http.MethodPost, path, map[string]any{"score": 1})
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatal("signal API exposed a write method", w.Code)
	}
}
