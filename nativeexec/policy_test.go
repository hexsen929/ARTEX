package nativeexec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicyRejectsRelativeAndControlPaths(t *testing.T) {
	for _, path := range []string{"", "relative", "/tmp/a\x00b", "/tmp/a\nb"} {
		if _, err := Canonical(path); err == nil {
			t.Fatalf("unsafe path accepted: %q", path)
		}
	}
}
func TestPolicyProtectsSecretsAndWorkspaceRoots(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(root, "secret.key")
	p := Policy{ReadRoots: []string{root}, WriteRoots: []string{work}, ProtectedFiles: []string{secret}, DatabaseEndpoints: []string{"127.0.0.1:5432"}}
	text, err := p.Profile()
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"(deny default)", "(deny file-link)", "(deny file-read* file-write* file-map-executable", "(deny file-write-unlink", "(deny network-outbound (remote ip \"127.0.0.1:5432\"))"} {
		if !strings.Contains(text, expected) {
			t.Errorf("missing policy boundary: %s", expected)
		}
	}
}
