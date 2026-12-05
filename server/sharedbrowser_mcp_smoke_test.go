package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
)

// Real packages and Chromium are installed only in the dedicated Actions job.
// The ordinary suite uses the synthetic bridge fixtures and skips this test.
func TestSharedBrowserMCPPackagesSmoke(t *testing.T) {
	root := os.Getenv("OPENAI_BROWSER_MCP_SMOKE_DIR")
	if root == "" {
		t.Skip("set OPENAI_BROWSER_MCP_SMOKE_DIR in the browser MCP smoke Actions job")
	}
	executable := os.Getenv("OPENAI_BROWSER_EXECUTABLE")
	if executable == "" {
		t.Fatal("the smoke job must provide its disposable Chromium executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("fixture HTTP request %s", r.URL.String())
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><title>OpenAI synthetic shared browser fixture</title><p id=fixture>Shared browser fixture</p>")
	}))
	defer page.Close()
	config := filepath.Join(t.TempDir(), "cloak.json")
	raw, _ := json.Marshal(map[string]any{"browser": map[string]any{"browserName": "chromium", "launchOptions": map[string]any{"executablePath": executable, "args": []string{"--lang=en-US"}}}})
	if err := os.WriteFile(config, raw, 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "node_modules", ".bin")
	servers := []*db.MCPServer{
		adapterFixture("browser", filepath.Join(bin, "playwright-mcp"), "--headless"),
		adapterFixture("browser-cloak", filepath.Join(bin, "playwright-mcp"), "--headless", "--isolated", "--config", config),
		adapterFixture("js-reverse", filepath.Join(bin, "js-reverse-mcp")),
		adapterFixture("jshook", filepath.Join(bin, "jshook")),
	}
	servers[3].Env = encodeJSON(map[string]string{"MCP_TOOL_PROFILE": "search", "MCP_LOG_ENABLED": "false", "PUPPETEER_HEADLESS": "true"})
	launch, err := sharedBrowserRunOptions(servers)
	if err != nil {
		t.Fatal(err)
	}
	b := newSharedBrowser(ctx, sharedBrowserConfig{ProfileDir: t.TempDir(), TraceCDP: func(client, direction string, frame json.RawMessage) {
		if ctx.Err() != nil {
			return
		}
		var message struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(frame, &message)
		method := message.Method
		if strings.HasPrefix(direction, "reply:") {
			method = strings.TrimPrefix(direction, "reply:")
		}
		if strings.HasPrefix(method, "Target.") || strings.HasPrefix(method, "Fetch.") || method == "Runtime.runIfWaitingForDebugger" || method == "Page.navigate" || method == "Page.domContentEventFired" || method == "Page.lifecycleEvent" || method == "Page.setLifecycleEventsEnabled" {
			t.Logf("CDP fixture client=%s %s %s", client, direction, frame)
		}
	}})
	t.Cleanup(b.Stop)
	var firstPID int
	var firstTools []actool.CoreTool
	for _, m := range servers {
		t.Logf("connecting %s", m.Name)
		dial, shared, revoke := prepareSharedBrowserMCP(ctx, b, m, agent.RunInfo{TaskID: 7}, "t7/i1", launch)
		if !shared {
			t.Fatalf("%s fell back to a private browser", m.Name)
		}
		t.Cleanup(revoke)
		cl, err := connectMCP(ctx, dial, ExecPrivilege{})
		if err != nil {
			t.Fatalf("connect %s: %v", m.Name, err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		tools, err := cl.Tools(ctx)
		if err != nil {
			t.Fatalf("tools/list %s: %v", m.Name, err)
		}
		for i, tool := range tools {
			tools[i] = newSharedBrowserTool(tool, b, dial, "t7/i1", "synthetic smoke")
		}
		call := func(name string, input map[string]any) {
			t.Helper()
			smokeBrowserToolCall(t, ctx, b, tools, name, input)
		}
		url := page.URL + "/?adapter=" + m.Name
		switch m.Name {
		case "browser", "browser-cloak":
			call("browser_navigate", map[string]any{"url": url})
		case "js-reverse":
			call("new_page", map[string]any{"url": url})
		case "jshook":
			call("activate_tools", map[string]any{"names": []string{"browser_launch", "browser_attach", "page_navigate", "browser_close"}})
			call("call_tool", map[string]any{"name": "browser_launch", "args": map[string]any{}})
			call("call_tool", map[string]any{"name": "page_navigate", "args": map[string]any{"url": page.URL + "/?before=reattach", "waitUntil": "domcontentloaded"}})
			// JSHook's named connect must also stay on the shared browser,
			// regardless of a stale endpoint in an agent-generated attach call.
			call("call_tool", map[string]any{"name": "browser_attach", "args": map[string]any{"browserURL": "http://127.0.0.1:1"}})
			call("call_tool", map[string]any{"name": "page_navigate", "args": map[string]any{"url": url, "waitUntil": "domcontentloaded"}})
			call("call_tool", map[string]any{"name": "browser_close", "args": map[string]any{}})
		}
		b.mu.Lock()
		pid, conn := b.cmd.Process.Pid, b.conn
		b.mu.Unlock()
		if firstPID == 0 {
			firstPID, firstTools = pid, tools
		}
		if pid != firstPID {
			t.Fatal("connecting another adapter replaced the shared Chromium process")
		}
		targets, err := conn.Call(ctx, "", "Target.getTargets", nil)
		if err != nil || !strings.Contains(string(targets), url) {
			t.Fatalf("%s did not navigate a tab in the server's browser: %s %v", m.Name, targets, err)
		}
		t.Logf("%s navigated the shared browser; Chromium stayed alive", m.Name)
	}
	// Earlier clients remain connected while later adapters initialize. Verify
	// the first Playwright client still works, and that operator take-over gates it.
	smokeBrowserToolCall(t, ctx, b, firstTools, "browser_navigate", map[string]any{"url": page.URL + "/?after=all-adapters"})
	b.SetOperator(true)
	tool := smokeBrowserTool(t, firstTools, "browser_navigate")
	wrapped := &sharedBrowserTool{CoreTool: tool, b: b, holder: "t7/i1", label: "synthetic smoke"}
	result, err := wrapped.Call(ctx, encodeJSON(map[string]any{"url": page.URL + "/?must-not-load"}), &actool.ToolContext{})
	if err != nil || !result.IsError || !strings.Contains(result.Flatten(), "human operator") {
		t.Fatalf("operator take-over was not enforced: %+v %v", result, err)
	}
	b.SetOperator(false)
	smokeBrowserToolCall(t, ctx, b, firstTools, "browser_navigate", map[string]any{"url": page.URL + "/?after=hand-back"})
}

func smokeBrowserTool(t *testing.T, tools []actool.CoreTool, name string) actool.CoreTool {
	t.Helper()
	for _, tool := range tools {
		if tool.Name() == name || strings.HasSuffix(tool.Name(), "__"+name) {
			return tool
		}
	}
	t.Fatalf("MCP did not advertise %s", name)
	return nil
}

func smokeBrowserToolCall(t *testing.T, ctx context.Context, b *sharedBrowser, tools []actool.CoreTool, name string, input map[string]any) {
	t.Helper()
	tool := smokeBrowserTool(t, tools, name)
	wrapped := &sharedBrowserTool{CoreTool: tool, b: b, holder: "t7/i1", label: "synthetic smoke"}
	result, err := wrapped.Call(ctx, encodeJSON(input), &actool.ToolContext{})
	var body struct {
		Success *bool `json:"success"`
	}
	_ = json.Unmarshal([]byte(result.Flatten()), &body)
	if err != nil || result.IsError || (body.Success != nil && !*body.Success) {
		t.Fatalf("%s: %v %s", name, err, result.Flatten())
	}
}
