package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLocalManifestPrecedenceAndHashChecks(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "tools")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(dir, "tools-manifest.local.json")
	if err := os.WriteFile(local, []byte(`{"tools":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_TOOLS_MANIFEST", "")
	if got := ManifestPathForData(data); got != local {
		t.Fatal(got)
	}
	override := filepath.Join(data, "override.json")
	t.Setenv("OPENAI_TOOLS_MANIFEST", override)
	if got := ManifestPathForData(data); got != override {
		t.Fatal(got)
	}
	content := []byte("synthetic fixture\n")
	path := filepath.Join(dir, "fixture")
	if err := os.WriteFile(path, content, 0700); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(content)
	entry := Entry{Name: "fixture", Path: "tools/fixture", Platform: runtime.GOOS + "/" + runtime.GOARCH, SHA256: hex.EncodeToString(hash[:]), Execution: "host"}
	if r := CheckEntry(entry, data); r.Status != StatusOK {
		t.Fatalf("%+v", r)
	}
	entry.SHA256 = hex.EncodeToString(make([]byte, 32))
	if r := CheckEntry(entry, data); r.Status != StatusMismatch {
		t.Fatalf("%+v", r)
	}
}
func TestManifestHashingCanBeCancelled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fileSHA256Context(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if rows := CheckContext(ctx, &Manifest{Tools: []Entry{{Name: "fixture", Path: path}}}, "."); len(rows) != 0 {
		t.Fatal(rows)
	}
}
func TestCatalogIsPackagedAndDoesNotClaimUnknownHashes(t *testing.T) {
	m, err := Load(filepath.Join("..", "packaging", "tools-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Tools) == 0 {
		t.Fatal("empty catalog")
	}
	for _, e := range m.Tools {
		if e.Name == "" || e.Path == "" || e.Execution == "" {
			t.Fatalf("incomplete entry: %+v", e)
		}
		if e.SHA256 != "" {
			t.Fatalf("source catalog must not claim unverified deployment hashes: %s", e.Name)
		}
	}
	b, err := os.ReadFile(filepath.Join("..", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`cp packaging/tools-manifest.json "$package_root/packaging/"`)) {
		t.Fatal("manifest not copied by package builder")
	}
}
