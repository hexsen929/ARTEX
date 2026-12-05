package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyKnowledgeDirIsExplicitAndEnvironmentWins(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"knowledge_dir":"old/redteam"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_CONFIG", path)
	t.Setenv("OPENAI_KB_DIR", "")
	if got, err := LegacyKnowledgeDir(); err != nil || got != filepath.Join(dir, "old", "redteam") {
		t.Fatalf("config import source = %q, %v", got, err)
	}
	t.Setenv("OPENAI_KB_DIR", "environment-source")
	if got, err := LegacyKnowledgeDir(); err != nil || got != "environment-source" {
		t.Fatalf("environment import source = %q, %v", got, err)
	}
	t.Setenv("OPENAI_KB_DIR", "")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LegacyKnowledgeDir(); err != nil || got != "" {
		t.Fatalf("unexpected implicit import source = %q, %v", got, err)
	}
	if err := os.WriteFile(path, []byte(`{broken`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LegacyKnowledgeDir(); err == nil {
		t.Fatal("silently ignored invalid config")
	}
}
