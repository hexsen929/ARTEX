package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/hexsen929/openai/c2"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func controlListenerFixture(t *testing.T, s *Server, token, kind, mode string) (int64, c2Listener) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	w := reportPortRequest(t, s, token, "POST", "/api/c2/listeners", map[string]any{"name": "fixture", "kind": kind, "bind_host": "127.0.0.1", "bind_port": port, "envelope": mode})
	var out struct {
		ID int64 `json:"id"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	t.Cleanup(func() {
		s.stopOperatorC2(out.ID)
		_, _ = s.m.pg.Exec(`DELETE FROM c2_tasks WHERE session_id IN(SELECT id FROM c2_sessions WHERE listener_id=$1)`, out.ID)
		_, _ = s.m.pg.Exec(`DELETE FROM c2_sessions WHERE listener_id=$1`, out.ID)
		_, _ = s.m.pg.Exec(`DELETE FROM c2_listeners WHERE id=$1`, out.ID)
	})
	l, err := s.c2Listener(t.Context(), out.ID)
	if err != nil {
		t.Fatal(err)
	}
	return out.ID, l
}
func TestControlC2NativeSecretsAuthenticationAndAtMostOnceDelivery(t *testing.T) {
	s, token, _ := pocTestServer(t)
	if w := reportPortRequest(t, s, "", "GET", "/api/c2/listeners", nil); w.Code != 401 {
		t.Fatal("anonymous controller", w.Code)
	}
	_, l := controlListenerFixture(t, s, token, "http_beacon", "gcm")
	var stored string
	if err := s.m.pg.QueryRow(`SELECT encryption_key FROM c2_listeners WHERE id=$1`, l.ID).Scan(&stored); err != nil || !strings.HasPrefix(stored, "enc:v1:") || stored == l.Key {
		t.Fatal("listener key not sealed by native secret.key", stored, err)
	}
	key, err := c2.ParseKey(l.Key)
	if err != nil {
		t.Fatal(err)
	}
	message := map[string]any{"type": "checkin", "token": l.Token, "implant": map[string]any{"uuid": "synthetic-only", "hostname": "fixture", "sleep_secs": 5}}
	raw, _ := json.Marshal(message)
	reply, err := s.handleOperatorC2(t.Context(), l, raw, "127.0.0.1:12345")
	if err != nil {
		t.Fatal(err)
	}
	var checkin struct {
		SessionID int64 `json:"session_id"`
	}
	if json.Unmarshal(reply, &checkin) != nil || checkin.SessionID < 1 {
		t.Fatal(string(reply))
	}
	id, status, err := s.queueOperatorC2Task(t.Context(), checkin.SessionID, json.RawMessage(`{"type":"shell","command":"synthetic-not-executed"}`), "manual")
	if err != nil || status != "queued" {
		t.Fatal(id, status, err)
	}
	var wg sync.WaitGroup
	counts := make(chan int, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tasks, err := s.claimOperatorC2Tasks(context.Background(), checkin.SessionID)
			if err != nil {
				counts <- 1000
			} else {
				counts <- len(tasks)
			}
		}()
	}
	wg.Wait()
	close(counts)
	total := 0
	for n := range counts {
		total += n
	}
	if total != 1 {
		t.Fatal("queued command redelivered", total)
	}
	if err = s.startOperatorC2(l.ID); err != nil {
		t.Fatal(err)
	}
	wire, _ := c2.Envelope{Key: key, Mode: "gcm"}.Seal(raw, "gcm")
	req := httptest.NewRequest("POST", l.Path, bytes.NewReader(wire))
	req.Header.Set("X-Implant-Token", l.Token)
	s.c2Ops.mu.Lock()
	handler := s.c2Ops.running[l.ID].server.Handler
	s.c2Ops.mu.Unlock()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	plain, _, err := (c2.Envelope{Key: key, Mode: "gcm"}).Open(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var after struct {
		Tasks []any `json:"tasks"`
	}
	if json.Unmarshal(plain, &after) != nil || len(after.Tasks) != 0 {
		t.Fatal("checkin replay reissued sent command", string(plain))
	}
	message["type"] = "result"
	message["session_id"] = checkin.SessionID
	message["results"] = []map[string]any{{"id": id, "output": "synthetic result", "status": "success"}}
	raw, _ = json.Marshal(message)
	if _, err = s.handleOperatorC2(t.Context(), l, raw, "127.0.0.1:12345"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.handleOperatorC2(t.Context(), l, raw, "127.0.0.1:12345"); err != nil {
		t.Fatal("duplicate result should be idempotent", err)
	}
	if err = s.m.pg.QueryRow(`SELECT status FROM c2_tasks WHERE id=$1`, id).Scan(&status); err != nil || status != "success" {
		t.Fatal(status, err)
	}
	w = reportPortRequest(t, s, token, http.MethodGet, fmt.Sprintf("/api/c2/listeners/%d/payload?os=darwin", l.ID), nil)
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte("python3")) {
		t.Fatal("actual payload generation missing", w.Code)
	}
}
