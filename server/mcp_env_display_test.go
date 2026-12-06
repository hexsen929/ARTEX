package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestMCPEnvDisplayPolicy(t *testing.T) {
	input := json.RawMessage(`{"NODE_EXTRA_CA_CERTS":"/test/ca.pem","PLAYWRIGHT_MCP_EXECUTABLE_PATH":"/test/chromium","JSHOOK_GUARD_RSS_MB":"1024","JSHOOK_MAX_INSTANCES":"2","API_KEY":"synthetic-secret","UNKNOWN":"123456","EMPTY":""}`)
	for _, transport := range []string{"stdio", "http", "sse"} {
		t.Run(transport, func(t *testing.T) {
			var got map[string]string
			if err := json.Unmarshal(maskMCPEnv(input, transport), &got); err != nil {
				t.Fatal(err)
			}
			for key, value := range map[string]string{
				"NODE_EXTRA_CA_CERTS": "/test/ca.pem", "PLAYWRIGHT_MCP_EXECUTABLE_PATH": "/test/chromium",
				"JSHOOK_GUARD_RSS_MB": "1024", "JSHOOK_MAX_INSTANCES": "2",
			} {
				want := "__masked__"
				if transport == "stdio" {
					want = value
				}
				if got[key] != want {
					t.Errorf("%s: got %q want %q", key, got[key], want)
				}
			}
			if got["API_KEY"] != "__masked__" || got["UNKNOWN"] != "__masked__" || got["EMPTY"] != "" {
				t.Fatal("credentials or unknown numeric values were exposed, or empty value changed")
			}
		})
	}
	for _, raw := range []string{
		`{"JSHOOK_MAX_INSTANCES":"not-a-limit"}`,
		`{"JSHOOK_GUARD_RSS_MB":"123\nsecret"}`,
		`{"NODE_EXTRA_CA_CERTS":"/test/ca.pem\nAPI_KEY=secret"}`,
	} {
		if got := string(maskMCPEnv(json.RawMessage(raw), "stdio")); !strings.Contains(got, "__masked__") {
			t.Fatal("unexpected content in a public configuration field was exposed")
		}
	}
}

func TestMCPEnvDisplayRetainsSecretsOnSave(t *testing.T) {
	s, _, request := trafficEvidenceServer(t)
	pg := s.m.PG()
	const secret = "synthetic-env-display-secret"
	id, err := pg.SaveMCP(&db.MCPServer{
		Name: "t-env-display", Transport: "stdio", Command: "npx", Args: json.RawMessage(`["synthetic-mcp"]`),
		Env: json.RawMessage(`{"NODE_EXTRA_CA_CERTS":"/test/ca.pem","API_KEY":"` + secret + `"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.DeleteMCP(id) })
	resp := request("GET", "/api/mcp", "")
	if resp.Code != 200 || strings.Contains(resp.Body.String(), secret) {
		t.Fatal("list failed or returned a stored credential")
	}
	var list struct{ Servers []db.MCPServer }
	if err := json.Unmarshal(resp.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var entry *db.MCPServer
	for i := range list.Servers {
		if list.Servers[i].ID == id {
			entry = &list.Servers[i]
		}
	}
	if entry == nil {
		t.Fatal("test MCP missing")
	}
	var env map[string]string
	_ = json.Unmarshal(entry.Env, &env)
	if env["NODE_EXTRA_CA_CERTS"] != "/test/ca.pem" || env["API_KEY"] != "__masked__" {
		t.Fatal("normal path and stored credential were not distinguished")
	}
	env["NODE_EXTRA_CA_CERTS"] = "/test/new-ca.pem"
	entry.Env, _ = json.Marshal(env)
	save := func(want int) {
		t.Helper()
		body, _ := json.Marshal(entry)
		if resp := request("POST", "/api/mcp", string(body)); resp.Code != want {
			t.Fatalf("save: HTTP %d want %d", resp.Code, want)
		}
	}
	save(200)
	stored, err := pg.ListMCP()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range stored {
		if m.ID == id && (!strings.Contains(string(m.Env), secret) || !strings.Contains(string(m.Env), "/test/new-ca.pem")) {
			t.Fatal("editing a public path overwrote the saved credential")
		}
	}
	entry.Args = json.RawMessage(`["different-destination"]`)
	save(400) // Keeping credentials for a different destination remains forbidden.
	entry.Args = json.RawMessage(`["synthetic-mcp"]`)
	env["API_KEY"] = ""
	entry.Env, _ = json.Marshal(env)
	save(200)
	stored, _ = pg.ListMCP()
	for _, m := range stored {
		if m.ID == id && strings.Contains(string(m.Env), secret) {
			t.Fatal("explicit clear did not remove the stored credential")
		}
	}
}
