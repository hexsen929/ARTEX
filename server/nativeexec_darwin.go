//go:build darwin

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/artex/nativeexec"
)

const nativeExecArg = "__artex-macos-exec"

func resolveNativeExecPrivilege(uid, gid int, explicit bool) (ExecPrivilege, bool, error) {
	mode := strings.TrimSpace(os.Getenv("ARTEX_MACOS_ISOLATION"))
	if mode == "" || mode == "off" {
		return ExecPrivilege{}, false, nil
	}
	if mode != "seatbelt" {
		return ExecPrivilege{}, true, errors.New("ARTEX_MACOS_ISOLATION must be off or seatbelt")
	}
	if explicit {
		return ExecPrivilege{}, true, errors.New("native macOS Seatbelt isolation does not use Linux -exec-uid/-exec-gid")
	}
	if os.Geteuid() == 0 {
		return ExecPrivilege{}, true, errors.New("run native macOS Seatbelt isolation as the ordinary server account, not root")
	}
	if _, err := os.Stat(nativeexec.SandboxExecutable); err != nil {
		return ExecPrivilege{}, true, fmt.Errorf("native macOS sandbox unavailable: %w", err)
	}
	return ExecPrivilege{Native: true, UID: uint32(os.Getuid()), GID: uint32(os.Getgid())}, true, nil
}
func nativeRegistryPath(executable string, pid int) string {
	return filepath.Join(filepath.Dir(executable), ".artex-executors", strconv.Itoa(pid)+".json")
}
func canonicalNative(path string) (string, error) { return nativeexec.Canonical(path) }
func prepareNativeExecPrivilege(p *ExecPrivilege, dataDir, keyDir, configPath string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	self, err = canonicalNative(self)
	if err != nil {
		return err
	}
	dataDir, err = canonicalNative(dataDir)
	if err != nil {
		return err
	}
	home := filepath.Join(dataDir, "exec-home")
	tmp := filepath.Join(home, "tmp")
	scripts := filepath.Join(dataDir, "exec-scripts")
	for _, dir := range []string{dataDir, home, tmp, scripts, filepath.Join(dataDir, "tasks"), filepath.Join(dataDir, "sessions")} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	registry := filepath.Dir(nativeRegistryPath(self, os.Getpid()))
	if err = os.MkdirAll(registry, 0o700); err != nil {
		return err
	}
	if st, e := os.Lstat(registry); e != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("native executor registry must be a real directory")
	}
	shimDir := filepath.Join(registry, strconv.Itoa(os.Getpid())+"-shim")
	if err = os.MkdirAll(shimDir, 0o700); err != nil {
		return err
	}
	realBash, err := exec.LookPath("bash")
	if err != nil {
		return err
	}
	realBash, err = canonicalNative(realBash)
	if err != nil {
		return err
	}
	policy := nativeexec.Policy{ReadRoots: []string{"/System", "/Library/Apple", "/usr", "/bin", "/sbin", "/opt/homebrew", "/usr/local", filepath.Join(dataDir, "tools"), scripts, filepath.Join(os.TempDir(), "norma")}, ReadFiles: []string{self, realBash}, WriteRoots: []string{filepath.Join(dataDir, "tasks"), filepath.Join(dataDir, "sessions"), home}}
	// Existing, explicitly configured SDK browser location and skill root are
	// public execution dependencies, not grants to the rest of the home directory.
	if dir, e := config.SkillDir(); e == nil && dir != "" {
		policy.ReadRoots = append(policy.ReadRoots, dir)
	}
	if dir := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); filepath.IsAbs(dir) {
		policy.ReadRoots = append(policy.ReadRoots, dir)
	}
	for _, dir := range filepath.SplitList(os.Getenv("ARTEX_MACOS_READ_ROOTS")) {
		if dir != "" {
			policy.ReadRoots = append(policy.ReadRoots, dir)
		}
	}
	for _, base := range []string{keyDir, filepath.Dir(self), dataDir} {
		if base != "" {
			for _, name := range []string{"jwt.key", "secret.key", "gate.key", ".env", "config.json"} {
				policy.ProtectedFiles = append(policy.ProtectedFiles, filepath.Join(base, name))
			}
		}
	}
	if configPath != "" {
		policy.ProtectedFiles = append(policy.ProtectedFiles, configPath)
	}
	if keyDir != "" {
		key, e := canonicalNative(keyDir)
		if e != nil {
			return e
		}
		if key != filepath.Dir(self) && key != dataDir {
			policy.ProtectedDirs = append(policy.ProtectedDirs, key)
		}
	}
	policy.ProtectedFiles = append(policy.ProtectedFiles, filepath.Join(dataDir, "traffic", "_ca", "mitmproxy-ca.pem"))
	for _, name := range []string{"transcripts", "mcp-private", "evidence", "archives", "task-archives", "reverse", "tunnels", "stage", ".delete-staging", "traffic/_index", "traffic/_blobs"} {
		policy.ProtectedDirs = append(policy.ProtectedDirs, filepath.Join(dataDir, name))
	}
	// Resolve the configured database before the environment is scrubbed. Block
	// every address of a local DB, including alternate local network interfaces.
	if dsn, _, e := config.PostgresDSN(); e == nil {
		for _, db := range isolationSpec(ExecPrivilege{}, IsolationTargets{DSN: dsn}).DB {
			ips, _ := net.LookupIP(db.Host)
			var endpoints []net.IP
			local := false
			for _, ip := range ips {
				if ip.IsLoopback() {
					local = true
				}
				endpoints = append(endpoints, ip)
			}
			if local {
				if addrs, e := net.InterfaceAddrs(); e == nil {
					for _, a := range addrs {
						if ipnet, ok := a.(*net.IPNet); ok {
							endpoints = append(endpoints, ipnet.IP)
						}
					}
				}
			}
			for _, ip := range endpoints {
				policy.DatabaseEndpoints = append(policy.DatabaseEndpoints, net.JoinHostPort(ip.String(), strconv.Itoa(int(db.Port))))
			}
		}
	}
	state := &nativeExecState{Policy: policy, Executable: self, RealBash: realBash, Home: home, Temp: tmp, ShimDir: shimDir, ParentPID: os.Getpid()}
	manifest := nativeRegistryPath(self, state.ParentPID)
	state.Policy.ReadFiles = append(state.Policy.ReadFiles, manifest)
	if _, err = state.Policy.Profile(); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(registry, ".manifest-")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err = temp.Chmod(0o600); err == nil {
		_, err = temp.Write(raw)
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, manifest); err != nil {
		return err
	}
	p.nativeState = state
	p.ScriptDir = scripts
	agent.SetFileToolProcess(&agent.FileToolProcess{NewCommand: func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, self, agent.FileToolHelperArg)
		cmd.Env = nativeProcessEnv(*p, os.Environ())
		if e := state.Policy.Wrap(cmd); e != nil {
			cmd.Err = e
		}
		return cmd
	}})
	return nil
}
func nativeProcessEnv(p ExecPrivilege, env []string) []string {
	out := executorEnv(env, nil)
	// Shells must not rediscover the SDK's initial-entry shim after confinement.
	path := os.Getenv("PATH")
	if p.nativeState != nil {
		var parts []string
		for _, part := range filepath.SplitList(path) {
			if part != p.nativeState.ShimDir {
				parts = append(parts, part)
			}
		}
		out = append(out, "PATH="+strings.Join(parts, string(os.PathListSeparator)), "HOME="+p.nativeState.Home, "XDG_CACHE_HOME="+filepath.Join(p.nativeState.Home, ".cache"), "TMPDIR="+p.nativeState.Temp)
	}
	return out
}
func installNativeBashShim(p ExecPrivilege) error {
	if p.nativeState == nil {
		return errors.New("native executor has not been prepared")
	}
	link := filepath.Join(p.nativeState.ShimDir, "bash")
	if existing, e := os.Readlink(link); e == nil {
		if existing != p.nativeState.Executable {
			return errors.New("native Bash shim points to another executable")
		}
	} else if e = os.Symlink(p.nativeState.Executable, link); e != nil {
		return e
	}
	return os.Setenv("PATH", p.nativeState.ShimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}
func loadNativeParentState() (*nativeExecState, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	self, err = canonicalNative(self)
	if err != nil {
		return nil, err
	}
	parent := os.Getppid()
	file := nativeRegistryPath(self, parent)
	st, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Getuid()) || !st.Mode().IsRegular() || st.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("native executor manifest is not a private server-owned regular file")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if len(raw) > 128<<10 {
		return nil, errors.New("native executor manifest too large")
	}
	var state nativeExecState
	if err = json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	if state.ParentPID != parent || state.Executable != self {
		return nil, errors.New("native executor parent or executable binding differs")
	}
	return &state, nil
}
func runNativeExecShimIfRequested(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	bash := filepath.Base(argv[0]) == "bash"
	if !bash && (len(argv) < 2 || argv[1] != nativeExecArg) {
		return false
	}
	state, err := loadNativeParentState()
	if err != nil {
		shimFail(fmt.Errorf("native executor refused: %w", err))
		return true
	}
	target := state.RealBash
	args := argv[1:]
	if !bash {
		if len(argv) < 4 || argv[2] != "--" {
			shimFail(errors.New("invalid native executor arguments"))
		}
		target = argv[3]
		args = argv[4:]
		if !filepath.IsAbs(target) {
			target, err = exec.LookPath(target)
			if err != nil {
				shimFail(err)
			}
		}
	}
	// Explicit MCP variables are retained exactly as in the Linux executor. The
	// control metadata itself comes from the parent-bound manifest, not env.
	keep := map[string]bool{}
	for _, name := range strings.Split(os.Getenv(envExecKeep), ",") {
		if name != "" {
			keep[name] = true
		}
	}
	env := executorEnv(os.Environ(), keep)
	p := ExecPrivilege{Native: true, nativeState: state}
	base := nativeProcessEnv(p, env)
	// Preserve explicitly configured MCP-only environment names after filtering.
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if keep[key] {
			base = append(base, kv)
		}
	}
	cmd := exec.Command(target, args...)
	if err = state.Policy.Wrap(cmd); err != nil {
		shimFail(err)
	}
	if err = syscall.Exec(cmd.Path, cmd.Args, base); err != nil {
		shimFail(err)
	}
	return true
}
func nativeIsolationSelfTest(p ExecPrivilege, t IsolationTargets) error {
	if p.nativeState == nil {
		return errors.New("native sandbox policy has not been prepared")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, path := range isolationSpec(p, t).Unreadable {
		if _, e := os.Stat(path); e == nil {
			if e = agent.ProbeFileToolProcess(ctx, path); e != nil {
				return fmt.Errorf("native file tool self-test: %w", e)
			}
		}
	}
	// Exercise the actual SDK Bash entry, not a separately constructed test jail.
	self, err := os.Executable()
	if err != nil {
		return err
	}
	spec := isolationSpec(p, t)
	raw, _ := json.Marshal(spec)
	cmd := exec.CommandContext(ctx, "bash", "-c", `exec "$0" __artex-native-isolation-probe`, self)
	cmd.Stdin = strings.NewReader(string(raw))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("native Bash sandbox self-test failed: %w: %s", err, stderr.String())
	}
	var report isolationProbeReport
	if err = json.Unmarshal(out, &report); err != nil {
		return err
	}
	if len(report.Failures) > 0 {
		return errors.New(strings.Join(report.Failures, "; "))
	}
	return nil
}
func runNativeIsolationProbe(argv []string) bool {
	if len(argv) < 2 || argv[1] != "__artex-native-isolation-probe" {
		return false
	}
	var spec isolationProbeSpec
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 128<<10)).Decode(&spec); err != nil {
		os.Exit(126)
	}
	report := isolationProbeReport{Failures: []string{}}
	for _, path := range spec.Unreadable {
		if f, e := os.Open(path); e == nil {
			f.Close()
			report.Failures = append(report.Failures, "native sandbox can read "+path)
		}
	}
	for _, dir := range spec.Unwritable {
		if f, e := os.CreateTemp(dir, ".native-probe-"); e == nil {
			name := f.Name()
			f.Close()
			os.Remove(name)
			report.Failures = append(report.Failures, "native sandbox can write protected root "+dir)
		}
	}
	for i := range spec.DB {
		if connectWithoutPassword(&spec.DB[i]) == nil {
			report.Failures = append(report.Failures, "native sandbox can connect to protected database")
		}
	}
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if !executorEnvAllowed(key) && !bashOwnEnv[key] {
			report.Failures = append(report.Failures, "unexpected executor environment variable "+key)
		}
	}
	_ = json.NewEncoder(os.Stdout).Encode(report)
	os.Exit(0)
	return true
}
