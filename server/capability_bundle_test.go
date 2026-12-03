package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCapabilityBundleLoadsThroughNativeRegistry(t *testing.T) {
	var manifest struct {
		BaseSkillHashes map[string]string `json:"base_skill_hashes"`
		Skills          []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Files  []struct {
				Path   string `json:"path"`
				SHA256 string `json:"sha256"`
			} `json:"files"`
		} `json:"skills"`
	}
	b, err := os.ReadFile(filepath.Join("..", "packaging", "local-capabilities", "skill-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &manifest); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..", "skills")
	reg, err := loadSkillsConfined(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reg.List()); got != 68 {
		t.Fatalf("native registry loaded %d entries, want 68", got)
	}
	for _, name := range []string{"pentest-execution", "pentest-redteam", "cdn-origin-tracing"} {
		if skill, ok := reg.Get(name); !ok || skill.Description == "" {
			t.Errorf("repair skill did not load through the native registry: %s", name)
		}
	}
	checkHash := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got := sha256.Sum256(data)
		if hex.EncodeToString(got[:]) != want {
			t.Errorf("content changed: %s", path)
		}
	}
	for rel, want := range manifest.BaseSkillHashes {
		checkHash(filepath.Join(root, filepath.FromSlash(rel)), want)
	}
	imported := 0
	for _, row := range manifest.Skills {
		if row.Status != "imported_source" {
			continue
		}
		imported++
		sk, ok := reg.Get(row.Name)
		if !ok {
			t.Errorf("skill not registered: %s", row.Name)
			continue
		}
		if sk.Description == "" {
			t.Errorf("frontmatter fell back for %s", row.Name)
		}
		for _, file := range row.Files {
			checkHash(filepath.Join(root, row.Name, filepath.FromSlash(file.Path)), file.SHA256)
		}
		body, err := os.ReadFile(filepath.Join(root, row.Name, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "BaaRai 接入说明") {
			t.Errorf("missing native-runtime adapter note: %s", row.Name)
		}
		if strings.Contains(string(body), "/Users/mac/") {
			t.Errorf("personal installation path retained: %s", row.Name)
		}
	}
	if imported != 53 {
		t.Fatalf("imported %d source entries, want 53", imported)
	}
	if _, ok := reg.Get("zz-probe"); ok {
		t.Error("test fixture imported")
	}
}

func TestCapabilityBundleKeepsOptionalMCPDisabled(t *testing.T) {
	var profile struct {
		Servers []struct {
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
		} `json:"servers"`
	}
	b, err := os.ReadFile(filepath.Join("..", "packaging", "local-capabilities", "mcp-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &profile); err != nil {
		t.Fatal(err)
	}
	if len(profile.Servers) != 5 {
		t.Fatalf("got %d optional definitions, want 5", len(profile.Servers))
	}
	fofa := false
	for _, m := range profile.Servers {
		if strings.EqualFold(m.Name, "browser") {
			t.Error("base browser definition duplicated")
		}
		if m.Enabled {
			t.Errorf("optional server default-enabled: %s", m.Name)
		}
		if m.Name == "fofa" {
			fofa = true
		}
	}
	if !fofa {
		t.Fatal("FOFA MCP definition is missing")
	}
	fofaScript, err := os.ReadFile(filepath.Join("..", "packaging", "local-capabilities", "fofa", "fofa_mcp.py"))
	if err != nil || !strings.Contains(string(fofaScript), "fofa_search") {
		t.Fatal("bundled FOFA stdlib MCP is missing")
	}
	shodan, err := os.ReadFile(filepath.Join("..", "skills", "shodan", "scripts", "shodan"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shodan), `KEY="${SHODAN_API_KEY:-}"`) {
		t.Error("Shodan wrapper must not embed a fallback credential")
	}
}
