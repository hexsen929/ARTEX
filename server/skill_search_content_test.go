package server

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillIndexBoundedTextPolicy(t *testing.T) {
	for _, path := range []string{"fixture/SKILL.md", "fixture/scripts/check.py", "fixture/scripts/check.PS1", "fixture/references/example.yaml", "fixture/assets/sample.http"} {
		if !operatorSkillIndexablePath(path) {
			t.Errorf("reference source %q excluded", path)
		}
	}
	for _, path := range []string{"fixture/.env", "fixture/.env.json", "fixture/secrets.json", "fixture/credentials-backup.txt", "fixture/token.cache.json", "fixture/.git/config", "fixture/node_modules/index.js", "fixture/dist/bundle.js", "fixture/keys/private.pem", "fixture/archive.zip"} {
		if operatorSkillIndexablePath(path) {
			t.Errorf("private or generated path %q included", path)
		}
	}
	for _, body := range [][]byte{
		[]byte("binary\x00fixture"), {0xff, 0xfe},
		[]byte(strings.Repeat("x", operatorSkillMaxFileBytes+1)),
		[]byte("-----BEGIN PRIVATE KEY-----\nsynthetic fixture"),
		[]byte(`{"api_key":"synthetic-secret-value-for-index-fixture"}`),
		[]byte(`password = "synthetic-password-value-for-fixture"`),
		[]byte(`Authorization: Bearer synthetic-credential-value-for-fixture`),
	} {
		if operatorSkillIndexableText(body) {
			t.Errorf("sensitive, binary or oversized content accepted: %.50q", body)
		}
	}
	if !operatorSkillIndexableText([]byte("# 合成技能\nprint('SCRIPT_SEARCH_FIXTURE')\n")) {
		t.Fatal("ordinary UTF-8 source excluded")
	}
}

func TestSkillScriptIndexRefreshAndDeletion(t *testing.T) {
	s, token, _ := pocTestServer(t)
	dir := filepath.Join(s.skillDir, "script-fixture")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"SKILL.md":              []byte("---\nname: script-fixture\ndescription: synthetic fixture\n---\nReference"),
		"scripts/check.py":      []byte("print('SCRIPT_ONLY_FIXTURE')\n"),
		"secrets.json":          []byte(`{"value":"PRIVATE_FILENAME_FIXTURE"}`),
		"scripts/binary.py":     []byte("BINARY_FIXTURE\x00"),
		"scripts/large.py":      []byte(strings.Repeat("x", operatorSkillMaxFileBytes+1)),
		"scripts/settings.json": []byte(`{"api_key":"synthetic-secret-value-for-index-fixture"}`),
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.py")
	if err := os.WriteFile(outside, []byte("OUTSIDE_SCRIPT_FIXTURE"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "scripts", "linked.py")); err != nil {
		t.Fatal(err)
	}
	n, err := s.indexOperatorSkills(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("indexed %d, want only skill and source: %v", n, err)
	}
	for _, q := range []string{"PRIVATE_FILENAME_FIXTURE", "BINARY_FIXTURE", "OUTSIDE_SCRIPT_FIXTURE", "synthetic-secret-value-for-index-fixture"} {
		hits, err := s.searchOperatorSkills(t.Context(), q, 10)
		if err != nil || len(hits) != 0 {
			t.Fatalf("excluded content %q searchable: %v %v", q, hits, err)
		}
	}
	hits, err := s.searchOperatorSkills(t.Context(), "SCRIPT_ONLY_FIXTURE", 10)
	if err != nil || len(hits) != 1 || hits[0].Kind != "source" {
		t.Fatalf("script keyword not indexed: %v %v", hits, err)
	}
	// Exercise the mutation route, not a manual reindex, when editing/deleting.
	w := reportPortRequest(t, s, token, http.MethodPut, "/api/skills/script-fixture/files/scripts/check.py", map[string]string{"content": "print('UPDATED_SCRIPT_FIXTURE')"})
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	for q, want := range map[string]int{"SCRIPT_ONLY_FIXTURE": 0, "UPDATED_SCRIPT_FIXTURE": 1} {
		hits, err := s.searchOperatorSkills(t.Context(), q, 10)
		if err != nil || len(hits) != want {
			t.Fatalf("mutation did not refresh %q: %v %v", q, hits, err)
		}
	}
	w = reportPortRequest(t, s, token, http.MethodDelete, "/api/skills/script-fixture/files/scripts/check.py", nil)
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	w = reportPortRequest(t, s, token, http.MethodGet, "/api/skills/search?q="+url.QueryEscape("UPDATED_SCRIPT_FIXTURE"), nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"skill":"script-fixture"`) {
		t.Fatal("deleted script remained searchable", w.Code, w.Body.String())
	}
}
