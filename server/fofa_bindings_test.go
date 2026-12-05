package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestFOFABindingPositiveIDs(t *testing.T) {
	for _, raw := range []string{"", "0", "-1", "+1", "01", " 1", "1.0", "9223372036854775808"} {
		if _, ok := fofaPositiveID(raw); ok {
			t.Errorf("accepted invalid id %q", raw)
		}
	}
	if id, ok := fofaPositiveID("42"); !ok || id != 42 {
		t.Fatal("canonical positive id refused")
	}
}

func TestFOFABindingsPreserveExistingVisibility(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	if m.pg == nil {
		m.Close()
		db.SkipNoPG(t)
	}
	defer m.Close()
	ctx, cancel := context.WithCancel(context.Background())
	s := New(ctx, m, t.TempDir(), t.TempDir(), t.TempDir())
	defer stopTestServer(t, s, cancel)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	fofaID, err := m.pg.SaveMCP(&db.MCPServer{Name: "fOfA", Transport: "stdio", Command: "synthetic-never-executed", Enabled: false, Env: json.RawMessage(`{"FOFA_KEY":"synthetic-retained"}`)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.pg.DeleteMCP(fofaID) }()
	agent, err := m.pg.GetAgentByKey("planner")
	if err != nil || agent == nil {
		t.Fatal("planner fixture unavailable", err)
	}
	handler := s.Handler()
	path := "/api/mcp/" + strconv.FormatInt(fofaID, 10) + "/fofa-bindings"
	body := `{"agent_id":"` + strconv.FormatInt(agent.ID, 10) + `","mcp_tool_name":""}`
	do := func(path, body, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := do(path, body, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request: %d %s", w.Code, w.Body.String())
	}
	for _, invalid := range []string{
		`{"agent_id":1,"mcp_tool_name":""}`,
		`{"agent_id":null,"mcp_tool_name":""}`,
		`{"agent_id":"0","mcp_tool_name":""}`,
		`{"agent_id":"1","mcp_tool_name":null}`,
		`{"agent_id":"1","mcp_tool_name":"fofa_search"}`,
		`{"agent_id":"1","mcp_tool_name":"","enabled":true}`,
		body + `{}`,
	} {
		if w := do(path, invalid, token); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid body %s: %d %s", invalid, w.Code, w.Body.String())
		}
	}
	if w := do("/api/mcp/0/fofa-bindings", body, token); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid MCP id: %d %s", w.Code, w.Body.String())
	}
	if w := do("/api/mcp/9223372036854775806/fofa-bindings", body, token); w.Code != http.StatusNotFound {
		t.Fatalf("missing MCP: %d %s", w.Code, w.Body.String())
	}
	if w := do(path, `{"agent_id":"9223372036854775806","mcp_tool_name":""}`, token); w.Code != http.StatusNotFound {
		t.Fatalf("missing agent: %d %s", w.Code, w.Body.String())
	}
	// Concurrent bootstrap calls add exactly one relation.
	var workers sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 8)
	for i := 0; i < cap(responses); i++ {
		workers.Add(1)
		go func() { defer workers.Done(); responses <- do(path, body, token) }()
	}
	workers.Wait()
	close(responses)
	inserted := 0
	for w := range responses {
		var result struct {
			OK       bool `json:"ok"`
			Inserted bool `json:"inserted"`
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.OK {
			t.Fatalf("concurrent bootstrap: %d %s", w.Code, w.Body.String())
		}
		if result.Inserted {
			inserted++
		}
	}
	if inserted != 1 {
		t.Fatalf("inserted %d relations, want one", inserted)
	}
	if _, err := m.pg.Exec(`UPDATE agent_visibility SET enabled=false WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2`, agent.ID, fofaID); err != nil {
		t.Fatal(err)
	}
	if w := do(path, body, token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"inserted":false`) {
		t.Fatalf("disabled row: %d %s", w.Code, w.Body.String())
	}
	var enabled bool
	if err := m.pg.QueryRow(`SELECT enabled FROM agent_visibility WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2 AND mcp_tool_name=''`, agent.ID, fofaID).Scan(&enabled); err != nil || enabled {
		t.Fatal("disabled relation was overwritten", err)
	}
	if _, err := m.pg.Exec(`DELETE FROM agent_visibility WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2`, agent.ID, fofaID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.pg.Exec(`INSERT INTO agent_visibility(agent_id,resource_kind,resource_id,mcp_tool_name,enabled) VALUES($1,'mcp',$2,'restricted-tool',false)`, agent.ID, fofaID); err != nil {
		t.Fatal(err)
	}
	if w := do(path, body, token); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"inserted":false`) {
		t.Fatalf("scoped row: %d %s", w.Code, w.Body.String())
	}
	var count int
	if err := m.pg.QueryRow(`SELECT count(*) FROM agent_visibility WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2`, agent.ID, fofaID).Scan(&count); err != nil || count != 1 {
		t.Fatal("scoped rule was broadened", count, err)
	}
	servers, err := m.pg.ListMCP()
	if err != nil {
		t.Fatal(err)
	}
	for _, server := range servers {
		if server.ID == fofaID && (server.Enabled || server.Command != "synthetic-never-executed" || !strings.Contains(string(server.Env), "synthetic-retained")) {
			t.Fatal("MCP configuration was changed")
		}
	}
	otherID, err := m.pg.SaveMCP(&db.MCPServer{Name: "fofa-binding-other-fixture", Transport: "stdio", Command: "synthetic-never-executed", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m.pg.DeleteMCP(otherID) }()
	if w := do("/api/mcp/"+strconv.FormatInt(otherID, 10)+"/fofa-bindings", body, token); w.Code != http.StatusBadRequest {
		t.Fatalf("non-FOFA defaults: %d %s", w.Code, w.Body.String())
	}
}
