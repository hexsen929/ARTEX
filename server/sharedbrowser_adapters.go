package server

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/hexsen929/openai/db"
)

type sharedBrowserAdapter string

const (
	sharedBrowserPlaywright sharedBrowserAdapter = "playwright"
	sharedBrowserJSReverse  sharedBrowserAdapter = "js-reverse"
	sharedBrowserJSHook     sharedBrowserAdapter = "jshook"
)

//go:embed sharedbrowser_bridge.mjs
var sharedBrowserNodeBridge string

// Match both the configured name and implementation. A custom server which
// happens to use one of these names must retain its original startup behavior.
func browserMCPAdapter(m *db.MCPServer) sharedBrowserAdapter {
	if m == nil || m.Transport != "stdio" {
		return ""
	}
	line := filepath.ToSlash(m.Command + " " + strings.Join(jsonStrSlice(m.Args), " "))
	switch m.Name {
	case browserMCPName, "browser-cloak":
		if strings.Contains(line, "playwright-mcp") || strings.Contains(line, "@playwright/mcp") {
			return sharedBrowserPlaywright
		}
	case "js-reverse":
		if strings.Contains(line, "js-reverse-mcp") {
			return sharedBrowserJSReverse
		}
	case "jshook":
		if strings.Contains(line, "@jshookmcp/jshook") || filepath.Base(m.Command) == "jshook" || filepath.Base(m.Command) == "jshookmcp" {
			return sharedBrowserJSHook
		}
	}
	return ""
}

type sharedBrowserLaunchOptions struct {
	Executable string
	Args       []string
	Proxy      string
	CACertPath string
}

// Read only browser startup settings from a Playwright config. Context settings
// (including broad certificate exceptions) never become shared-browser flags.
func browserMCPLaunchOptions(m *db.MCPServer) (sharedBrowserLaunchOptions, error) {
	var out sharedBrowserLaunchOptions
	args := jsonStrSlice(m.Args)
	var configPath string
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			configPath = args[i+1]
			i++
		} else if v, ok := strings.CutPrefix(args[i], "--config="); ok {
			configPath = v
		} else if args[i] == "--executable-path" && i+1 < len(args) {
			out.Executable = args[i+1]
			i++
		} else if v, ok := strings.CutPrefix(args[i], "--executable-path="); ok {
			out.Executable = v
		}
	}
	if configPath != "" {
		var config struct {
			Browser struct {
				LaunchOptions struct {
					ExecutablePath string   `json:"executablePath"`
					Args           []string `json:"args"`
					Proxy          struct {
						Server string `json:"server"`
					} `json:"proxy"`
				} `json:"launchOptions"`
			} `json:"browser"`
		}
		raw, err := os.ReadFile(configPath)
		if err != nil {
			return out, fmt.Errorf("read %s browser config: %w", m.Name, err)
		}
		if err := json.Unmarshal(raw, &config); err != nil {
			return out, fmt.Errorf("decode %s browser config: %w", m.Name, err)
		}
		launch := config.Browser.LaunchOptions
		if out.Executable == "" {
			out.Executable = launch.ExecutablePath
		}
		out.Args = sharedBrowserExtraArgs(launch.Args)
		out.Proxy = launch.Proxy.Server
	}
	env := jsonStrMap(m.Env)
	proxy, cert := browserMCPProxy(args, env)
	if proxy != "" {
		out.Proxy = proxy
	}
	out.CACertPath = cert
	if out.Proxy != "" && out.CACertPath == "" {
		out.CACertPath = strings.TrimSpace(env["NODE_EXTRA_CA_CERTS"])
	}
	return out, nil
}

// All configured MCPs must attach to the same engine and profile. Prefer
// the explicitly configured cloak engine, then the stock browser. Otherwise
// processing the second MCP could restart the first MCP's live browser.
func sharedBrowserRunOptions(servers []*db.MCPServer) (sharedBrowserLaunchOptions, error) {
	var selected *db.MCPServer
	for _, name := range []string{"browser-cloak", browserMCPName} {
		for _, m := range servers {
			if m.Enabled && m.Name == name && browserMCPAdapter(m) == sharedBrowserPlaywright {
				selected = m
				break
			}
		}
		if selected != nil {
			break
		}
	}
	var out sharedBrowserLaunchOptions
	var err error
	if selected != nil {
		out, err = browserMCPLaunchOptions(selected)
		if err != nil {
			return out, err
		}
	}
	// The seeded browser carries the current capture proxy and pinned CA. Use
	// those for every adapter, even when cloak supplies the browser executable.
	for _, m := range servers {
		if m.Enabled && m.Name == browserMCPName && browserMCPAdapter(m) == sharedBrowserPlaywright {
			proxy, cert := browserMCPProxy(jsonStrSlice(m.Args), jsonStrMap(m.Env))
			if proxy != "" {
				out.Proxy, out.CACertPath = proxy, cert
			}
			break
		}
	}
	return out, nil
}

// Browser profiles, debug transport and capture TLS are owned by OpenAI. Retain
// the configured engine's other flags without allowing a second debug listener
// or a different user-data-dir to bypass the shared browser's scope.
func sharedBrowserExtraArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, _, hasValue := strings.Cut(a, "=")
		switch name {
		case "--user-data-dir", "--remote-debugging-port", "--remote-debugging-address", "--proxy-server", "--proxy-bypass-list", "--ignore-certificate-errors-spki-list", "--window-size":
			if !hasValue {
				i++
			}
			continue
		case "--headless", "--remote-debugging-pipe", "--ignore-certificate-errors", "--ignore-ssl-errors":
			continue
		}
		out = append(out, a)
	}
	return out
}

func sharedBrowserAdapterConfig(m *db.MCPServer, endpoint, executable string) (*db.MCPServer, error) {
	cp := *m
	args := jsonStrSlice(m.Args)
	switch browserMCPAdapter(m) {
	case sharedBrowserPlaywright:
		cp.Args = encodeJSON(sharedBrowserMCPArgs(args, endpoint))
	case sharedBrowserJSReverse, sharedBrowserJSHook:
		env := jsonStrMap(m.Env)
		if env == nil {
			env = map[string]string{}
		}
		env["OPENAI_SHARED_BROWSER_CDP_ENDPOINT"] = endpoint
		env["OPENAI_SHARED_BROWSER_ADAPTER"] = string(browserMCPAdapter(m))
		preload := "--import=data:text/javascript;base64," + base64.StdEncoding.EncodeToString([]byte(sharedBrowserNodeBridge))
		env["NODE_OPTIONS"] = strings.TrimSpace(env["NODE_OPTIONS"] + " " + preload)
		if browserMCPAdapter(m) == sharedBrowserJSReverse {
			u, err := url.Parse(endpoint)
			if err != nil {
				return nil, fmt.Errorf("parse shared browser endpoint: %w", err)
			}
			u.Scheme = "http"
			args = stripJSReverseBrowserArgs(args)
			cp.Args = encodeJSON(append(args, "--browserUrl", u.String()))
		} else if executable != "" {
			// JSHook validates these paths before calling Puppeteer.launch. Its
			// launch is redirected to CDP, but the validation must still succeed.
			for _, key := range []string{"CHROME_PATH", "PUPPETEER_EXECUTABLE_PATH", "BROWSER_EXECUTABLE_PATH"} {
				env[key] = executable
			}
		}
		cp.Env = encodeJSON(env)
	default:
		return nil, fmt.Errorf("unsupported shared browser MCP %q", m.Name)
	}
	return &cp, nil
}

func stripJSReverseBrowserArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		name, _, hasValue := strings.Cut(args[i], "=")
		switch name {
		case "--browserUrl", "--browser-url", "-u":
			if !hasValue {
				i++
			}
			continue
		case "--cloak", "--no-cloak", "--isolated", "--no-isolated":
			if !hasValue && i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
				i++
			}
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// Use JSHook's own connect-key fast path for every explicit lifecycle call.
// Launching and then reconnecting with a different input endpoint leaves its
// cached PageController pointing at the disconnected browser's Frame objects.
// The process bridge still covers nested workflows and borrowed-browser cleanup.
func sharedBrowserJSHookInput(name string, input json.RawMessage, endpoint string) (json.RawMessage, error) {
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	var envelope map[string]json.RawMessage
	dispatch := name == "call_tool"
	if dispatch {
		if err := json.Unmarshal(input, &envelope); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(envelope["name"], &name); err != nil {
			return nil, err
		}
		input = envelope["args"]
	}
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	switch name {
	case "browser_launch", "browser_attach", "browser_list_tabs":
	default:
		if dispatch {
			return encodeJSON(envelope), nil
		}
		return input, nil
	}
	if endpoint == "" {
		return nil, fmt.Errorf("missing per-run CDP endpoint")
	}
	args := map[string]json.RawMessage{}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &args); err != nil {
			return nil, err
		}
	}
	if args == nil {
		args = map[string]json.RawMessage{}
	}
	for _, key := range []string{"browserURL", "autoConnect", "userDataDir", "channel"} {
		delete(args, key)
	}
	args["wsEndpoint"] = encodeJSON(endpoint)
	if name == "browser_launch" {
		args["mode"], args["driver"] = encodeJSON("connect"), encodeJSON("chrome")
	}
	if dispatch {
		envelope["args"] = encodeJSON(args)
		return encodeJSON(envelope), nil
	}
	return encodeJSON(args), nil
}

// The distributed image has playwright-mcp on PATH. Native installations may
// only have the already cached npx package (for example browser-cloak). Reuse
// that package without downloading or changing the saved MCP configuration.
func browserMCPCommand(m *db.MCPServer) (string, []string) {
	args := jsonStrSlice(m.Args)
	if browserMCPAdapter(m) == sharedBrowserPlaywright && m.Command == "playwright-mcp" {
		if _, err := exec.LookPath(m.Command); err != nil {
			if npx, err := exec.LookPath("npx"); err == nil {
				return npx, append([]string{"--offline", "--no-install", "@playwright/mcp"}, args...)
			}
		}
	}
	return m.Command, args
}
