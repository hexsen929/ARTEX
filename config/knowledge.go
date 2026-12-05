package config

import (
	"os"
	"path/filepath"
	"strings"
)

// LegacyKnowledgeDir resolves an optional, explicitly configured legacy import
// source. Reading this value never opens or imports the old database. Relative
// file settings are anchored to config.json, so a launcher CWD cannot change the
// selected source. Environment overrides retain their normal CWD semantics.
func LegacyKnowledgeDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("OPENAI_KB_DIR")); dir != "" {
		return dir, nil
	}
	cfg, err := Load()
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(cfg.KnowledgeDir)
	if dir != "" && !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(Path()), dir)
	}
	return dir, nil
}
