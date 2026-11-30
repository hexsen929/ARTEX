//go:build darwin

package server

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/agent"
	actool "github.com/Autumn-27/norma/tool"
)

func nativeFixture(t *testing.T) (ExecPrivilege, IsolationTargets, string) {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	keys := filepath.Join(root, "keys")
	skills := filepath.Join(root, "skills")
	work := filepath.Join(data, "tasks", "1", "main")
	for _, dir := range []string{work, keys, skills} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"jwt.key", "secret.key"} {
		if err := os.WriteFile(filepath.Join(keys, key), []byte("synthetic-native-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := filepath.Join(root, "config.json")
	raw, _ := json.Marshal(map[string]any{"skill_dir": skills})
	if err := os.WriteFile(cfg, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARTEX_CONFIG", cfg)
	t.Setenv("ARTEX_MACOS_ISOLATION", "seatbelt")
	t.Setenv("PATH", os.Getenv("PATH"))
	t.Setenv("ARTEX_NATIVE_SECRET_SENTINEL", "do-not-forward-to-tools")
	p, err := ResolveExecPrivilege(DefaultExecUID, DefaultExecGID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Native || p.Enabled {
		t.Fatal("native isolation must not grant root or use the Linux identity path")
	}
	if err = PrepareExecPrivilege(&p, data, keys, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		agent.SetFileToolProcess(nil)
		if p.nativeState != nil {
			os.Remove(nativeRegistryPath(p.nativeState.Executable, os.Getpid()))
			os.RemoveAll(p.nativeState.ShimDir)
		}
	})
	if err = InstallBashShim(p); err != nil {
		t.Fatal(err)
	}
	return p, IsolationTargets{DataDir: data, KeyDir: keys, ConfigPath: cfg, SkillDir: skills}, work
}
func TestDarwinNativeSDKShellMCPAndCustomToolConfinement(t *testing.T) {
	p, targets, work := nativeFixture(t)
	if err := IsolationSelfTest(p, targets); err != nil {
		t.Fatalf("actual native startup self-test: %v", err)
	}
	script := `printf allowed > allowed.txt; if cat "$1" >/dev/null 2>&1; then exit 17; fi; test -z "$ARTEX_NATIVE_SECRET_SENTINEL"; printf native-ok`
	secret := filepath.Join(targets.KeyDir, "secret.key")
	// The real SDK Bash tool exercises its own PATH lookup and environment merge.
	var bash actool.CoreTool
	for _, tool := range actool.DefaultTools() {
		if tool.Name() == "Bash" {
			bash = tool
			break
		}
	}
	if bash == nil {
		t.Fatal("native SDK Bash tool missing")
	}
	payload, _ := json.Marshal(map[string]any{"command": "/bin/sh -c " + shellQuote(script) + " probe " + shellQuote(secret)})
	r, err := bash.Call(context.Background(), payload, &actool.ToolContext{WorkingDir: work})
	if err != nil || r.IsError || !strings.Contains(r.Flatten(), "native-ok") {
		t.Fatalf("SDK Bash bypassed confinement or stopped working: %v %s", err, r.Flatten())
	}
	// The native MCP stdio launcher must use the same policy.
	command, args, err := execDropCommand(p, "/bin/sh", []string{"-c", script, "probe", secret})
	if err != nil {
		t.Fatal(err)
	}
	mcp := exec.Command(command, args...)
	mcp.Dir = work
	mcp.Env = os.Environ()
	out, err := mcp.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "native-ok") {
		t.Fatalf("MCP stdio confinement failed: %v %s", err, out)
	}
	// Server-owned custom tools do not go through the SDK Bash shim.
	custom := exec.Command("/bin/sh", "-c", script, "probe", secret)
	custom.Dir = work
	custom.Env = agentProcessEnv(p)
	applyExecCredential(custom, p)
	out, err = custom.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "native-ok") {
		t.Fatalf("custom tool confinement failed: %v %s", err, out)
	}
}
func TestDarwinNativeFileWorkerAndReadDescriptor(t *testing.T) {
	p, targets, work := nativeFixture(t)
	process := &agent.FileToolProcess{NewCommand: func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, p.nativeState.Executable, agent.FileToolHelperArg)
		cmd.Env = nativeProcessEnv(p, os.Environ())
		if err := p.nativeState.Policy.Wrap(cmd); err != nil {
			cmd.Err = err
		}
		return cmd
	}}
	if err := os.WriteFile(filepath.Join(work, "hello.txt"), []byte("hello from workspace"), 0o600); err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"file_path":"hello.txt"}`)
	result, err := process.Call(context.Background(), "Read", targets.DataDir, work, input, &actool.ToolContext{WorkingDir: work})
	if err != nil || result.IsError || !strings.Contains(result.Flatten(), "hello from workspace") {
		t.Fatalf("native read worker failed: %v %s", err, result.Flatten())
	}
	file, err := process.Open(targets.DataDir, work, "hello.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 64)
	n, err := file.Read(buffer)
	file.Close()
	if err != nil || string(buffer[:n]) != "hello from workspace" {
		t.Fatalf("read-only descriptor transfer failed: %v", err)
	}
	if _, err = process.Open(targets.DataDir, work, filepath.Join(targets.KeyDir, "secret.key"), false); err == nil {
		t.Fatal("file worker opened backend secret")
	}
	if err = agent.ProbeFileToolProcess(context.Background(), filepath.Join(targets.KeyDir, "secret.key")); err != nil {
		t.Fatal(err)
	}
}
func shellQuote(text string) string { return "'" + strings.ReplaceAll(text, "'", "'\\''") + "'" }
