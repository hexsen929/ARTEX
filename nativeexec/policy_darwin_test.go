//go:build darwin

package nativeexec

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinSeatbeltKernelConfinement(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(root, "secret.key")
	if err := os.WriteFile(secret, []byte("synthetic-native-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	public := filepath.Join(work, "public")
	if err := os.WriteFile(public, []byte("public"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := Policy{ReadRoots: []string{"/System", "/usr", "/bin", "/sbin"}, WriteRoots: []string{work}, ProtectedFiles: []string{secret}}
	script := `set -eu
[ "$(cat "$1/public")" = public ]
printf ok > "$1/output"
if cat "$2" >/dev/null 2>&1; then exit 11; fi
if /bin/sh -c 'cat "$1"' child "$2" >/dev/null 2>&1; then exit 12; fi
if env -i PATH=/bin:/usr/bin /bin/sh -c 'cat "$1"' child "$2" >/dev/null 2>&1; then exit 13; fi
if /bin/sh -c 'printf bad > "$1"' child "$2" >/dev/null 2>&1; then exit 14; fi
if ln "$2" "$1/secret-link" >/dev/null 2>&1; then exit 15; fi
printf sandbox-ok`
	cmd := exec.Command("/bin/sh", "-c", script, "probe", work, secret)
	if err := p.Wrap(cmd); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Seatbelt confinement failed: %v: %s", err, out)
	}
	if string(out) != "sandbox-ok" {
		t.Fatalf("unexpected probe response %q", out)
	}
	if raw, _ := os.ReadFile(secret); string(raw) != "synthetic-native-secret" {
		t.Fatal("protected server file changed")
	}
}
func TestDarwinNetworkProbeChild(t *testing.T) {
	addr := os.Getenv("ARTEX_NATIVE_TEST_ADDR")
	if addr == "" {
		t.Skip("sandbox subprocess helper")
	}
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		conn.Close()
		fmt.Fprintln(os.Stderr, "sandbox reached protected database fixture")
		os.Exit(9)
	}
	os.Exit(0)
}
func TestDarwinSeatbeltBlocksProtectedDatabase(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{ReadRoots: []string{"/System", "/usr", "/bin", "/sbin"}, ReadFiles: []string{self}, DatabaseEndpoints: []string{l.Addr().String()}}
	cmd := exec.Command(self, "-test.run=^TestDarwinNetworkProbeChild$")
	cmd.Env = append(os.Environ(), "ARTEX_NATIVE_TEST_ADDR="+l.Addr().String())
	if err = p.Wrap(cmd); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("protected DB endpoint was reachable or probe failed: %v: %s", err, out)
	}
}
