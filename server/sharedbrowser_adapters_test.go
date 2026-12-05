package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

func adapterFixture(name, command string, args ...string) *db.MCPServer {
	return &db.MCPServer{Name: name, Transport: "stdio", Command: command, Args: encodeJSON(args), Enabled: true}
}

func TestSharedBrowserAdaptersMatchImplementation(t *testing.T) {
	for _, tt := range []struct {
		m    *db.MCPServer
		want sharedBrowserAdapter
	}{
		{nil, ""},
		{adapterFixture("browser", "playwright-mcp"), sharedBrowserPlaywright},
		{adapterFixture("browser-cloak", "npx", "-y", "@playwright/mcp"), sharedBrowserPlaywright},
		{adapterFixture("js-reverse", "npx", "js-reverse-mcp"), sharedBrowserJSReverse},
		{adapterFixture("jshook", "node", "--import", "/synthetic/guard.mjs", "/synthetic/node_modules/@jshookmcp/jshook/dist/index.mjs"), sharedBrowserJSHook},
		{adapterFixture("jshook", "jshookmcp"), sharedBrowserJSHook},
		{adapterFixture("browser-cloak", "custom-mcp"), ""},
		{adapterFixture("jshook", "custom-mcp"), ""},
		{adapterFixture("js-reverse", "custom-mcp"), ""},
		{adapterFixture("other", "playwright-mcp"), ""},
		{&db.MCPServer{Name: "browser", Transport: "http", Command: "playwright-mcp"}, ""},
	} {
		if got := browserMCPAdapter(tt.m); got != tt.want {
			t.Errorf("%+v: got %q, want %q", tt.m, got, tt.want)
		}
	}
}

func TestSharedBrowserAdapterConfigIsEphemeral(t *testing.T) {
	const endpoint = "ws://127.0.0.1:9222/cdp/0123456789abcdef/devtools/browser"
	for _, m := range []*db.MCPServer{
		adapterFixture("browser-cloak", "npx", "-y", "@playwright/mcp", "--headless", "--isolated", "--config", "/synthetic/cloak.json"),
		adapterFixture("js-reverse", "npx", "js-reverse-mcp", "--cloak=false", "--isolated", "--browserUrl", "http://old.invalid:9222", "--allowedRoots", "/synthetic/artifacts"),
		adapterFixture("jshook", "node", "--import", "/synthetic/guard.mjs", "/synthetic/node_modules/@jshookmcp/jshook/dist/index.mjs"),
	} {
		m.Env = encodeJSON(map[string]string{"NODE_OPTIONS": "--max-old-space-size=512", "FIXTURE_SETTING": "retained"})
		before, _ := json.Marshal(m)
		got, err := sharedBrowserAdapterConfig(m, endpoint, "/synthetic/cloak-chromium")
		if err != nil {
			t.Fatal(err)
		}
		after, _ := json.Marshal(m)
		if string(before) != string(after) {
			t.Fatal("adapter mutated the persisted MCP row")
		}
		args, env := jsonStrSlice(got.Args), jsonStrMap(got.Env)
		if m.Name == "browser-cloak" {
			if strings.Contains(strings.Join(args, " "), "--isolated") || !strings.HasSuffix(strings.Join(args, " "), "--cdp-endpoint "+endpoint) {
				t.Fatalf("cloak was not redirected: %v", args)
			}
			continue
		}
		if env["OPENAI_SHARED_BROWSER_CDP_ENDPOINT"] != endpoint || env["FIXTURE_SETTING"] != "retained" || !strings.HasPrefix(env["NODE_OPTIONS"], "--max-old-space-size=512 --import=data:text/javascript;base64,") {
			t.Fatalf("missing per-run bridge or lost configured env: %v", env)
		}
		if m.Name == "js-reverse" {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "--cloak") || strings.Contains(joined, "--isolated") || strings.Contains(joined, "old.invalid") || !strings.Contains(joined, "--allowedRoots /synthetic/artifacts --browserUrl http://127.0.0.1:9222/cdp/") {
				t.Fatalf("incorrect JS reverse arguments: %v", args)
			}
		} else if env["CHROME_PATH"] != "/synthetic/cloak-chromium" || !reflect.DeepEqual(args, jsonStrSlice(m.Args)) {
			t.Fatal("JSHook lost its startup guard or selected engine")
		}
	}
}

func TestSharedBrowserRunOptionsPreserveCloakAndCapture(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "browser.json")
	if err := os.WriteFile(config, []byte(`{"browser":{"launchOptions":{"executablePath":"/synthetic/cloak","args":["--fingerprint=1234","--user-data-dir=/wrong","--ignore-certificate-errors"],"proxy":{"server":"http://old.invalid:8000"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	stock := adapterFixture("browser", "playwright-mcp", "--proxy-server", "http://127.0.0.1:8788")
	stock.Env = encodeJSON(map[string]string{"NODE_EXTRA_CA_CERTS": "/synthetic/recording-ca.pem"})
	cloak := adapterFixture("browser-cloak", "npx", "@playwright/mcp", "--config", config)
	want := sharedBrowserLaunchOptions{Executable: "/synthetic/cloak", Args: []string{"--fingerprint=1234"}, Proxy: "http://127.0.0.1:8788", CACertPath: "/synthetic/recording-ca.pem"}
	for _, rows := range [][]*db.MCPServer{{stock, cloak}, {cloak, stock}} {
		got, err := sharedBrowserRunOptions(rows)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v (%v), want %+v", got, err, want)
		}
	}
	cloak.Enabled = false
	got, err := sharedBrowserRunOptions([]*db.MCPServer{cloak, stock})
	if err != nil || got.Executable != "" {
		t.Fatalf("disabled cloak config must not override the active engine: %+v %v", got, err)
	}
	cloak.Enabled = true
	cloak.Args = encodeJSON([]string{"@playwright/mcp", "--config", filepath.Join(dir, "missing.json")})
	if _, err := sharedBrowserRunOptions([]*db.MCPServer{cloak}); err == nil {
		t.Fatal("missing cloak config silently changed engines")
	}
}

func TestSharedBrowserAdapterAcceptsNullEnvironment(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`{}`)} {
		m := adapterFixture("js-reverse", "npx", "js-reverse-mcp")
		m.Env = raw
		got, err := sharedBrowserAdapterConfig(m, "ws://127.0.0.1:9222/cdp/0123456789abcdef/devtools/browser", "")
		if err != nil || jsonStrMap(got.Env)["OPENAI_SHARED_BROWSER_ADAPTER"] != "js-reverse" {
			t.Fatalf("empty MCP environment was not initialized: %v", err)
		}
	}
}

func TestJSHookLifecycleUsesStableNativeConnectionKey(t *testing.T) {
	const endpoint = "ws://127.0.0.1:9222/cdp/0123456789abcdef/devtools/browser"
	for _, tt := range []struct{ name, input string }{
		{"mcp__jshook__browser_launch", `{"mode":"launch","browserURL":"http://old.invalid","headless":true}`},
		{"mcp__jshook__call_tool", `{"name":"browser_launch","args":{"mode":"launch"}}`},
		{"mcp__jshook__call_tool", `{"name":"browser_attach","args":{"browserURL":"http://old.invalid","pageIndex":1}}`},
		{"mcp__jshook__browser_list_tabs", `{}`},
	} {
		out, err := sharedBrowserJSHookInput(tt.name, json.RawMessage(tt.input), endpoint)
		if err != nil {
			t.Fatal(err)
		}
		var args map[string]json.RawMessage
		if err := json.Unmarshal(out, &args); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(tt.name, "__call_tool") {
			if err := json.Unmarshal(args["args"], &args); err != nil {
				t.Fatal(err)
			}
		}
		var got string
		if err := json.Unmarshal(args["wsEndpoint"], &got); err != nil || got != endpoint || strings.Contains(string(out), "old.invalid") {
			t.Fatalf("lifecycle input did not keep the shared connect key: %s %v", out, err)
		}
		if strings.Contains(tt.input, "launch") && string(args["mode"]) != `"connect"` {
			t.Fatalf("explicit launch must use native connect mode: %s", out)
		}
	}
}

func TestSharedBrowserExtraArgsProtectOwnedSettings(t *testing.T) {
	in := []string{"--fingerprint", "1234", "--user-data-dir", "/wrong", "--remote-debugging-port=9222", "--remote-debugging-pipe", "--proxy-server=http://other.invalid", "--ignore-certificate-errors", "--ignore-certificate-errors-spki-list=other", "--headless=false", "--no-sandbox"}
	want := []string{"--fingerprint", "1234", "--no-sandbox"}
	if got := sharedBrowserExtraArgs(in); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestSharedBrowserAdaptersReuseOneRunningProfile(t *testing.T) {
	b := newSharedBrowser(context.Background(), sharedBrowserConfig{})
	b.conn = &cdpConn{}
	b.profileScope = "task-7"
	b.executable = "/synthetic/chromium"
	for _, m := range []*db.MCPServer{
		adapterFixture("browser", "playwright-mcp"),
		adapterFixture("browser-cloak", "npx", "@playwright/mcp"),
		adapterFixture("js-reverse", "npx", "js-reverse-mcp"),
		adapterFixture("jshook", "jshook"),
	} {
		dial, shared, revoke := prepareSharedBrowserMCP(context.Background(), b, m, agent.RunInfo{TaskID: 7}, "t7/i1", sharedBrowserLaunchOptions{})
		if !shared || dial == m || revoke == nil {
			t.Fatalf("%s did not reuse the running browser", m.Name)
		}
		revoke()
	}
	if b.cdpProxy != nil {
		b.cdpProxy.Close()
	}
}

func TestSharedBrowserNodeBridge(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the synthetic MCP bridge fixtures")
	}
	cmd := exec.Command(node, "--test", "sharedbrowser_bridge_test.mjs")
	cmd.Env = append(os.Environ(), "OPENAI_SHARED_BROWSER_CDP_ENDPOINT=", "OPENAI_SHARED_BROWSER_ADAPTER=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("MCP bridge fixtures: %v\n%s", err, out)
	}
}

func TestBrowserMCPMissingBinaryUsesCachedPackageOnly(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("synthetic executable fixture uses Unix permissions")
	}
	dir := t.TempDir()
	npx := filepath.Join(dir, "npx")
	if err := os.WriteFile(npx, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	m := adapterFixture("browser", "playwright-mcp", "--headless")
	command, args := browserMCPCommand(m)
	if command != npx || !reflect.DeepEqual(args, []string{"--offline", "--no-install", "@playwright/mcp", "--headless"}) {
		t.Fatalf("fallback must use only the cached package: %s %v", command, args)
	}
	m.Command = "/custom/playwright-mcp"
	if command, _ := browserMCPCommand(m); command != m.Command {
		t.Fatal("explicit custom executable was replaced")
	}
}
