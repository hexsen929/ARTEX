package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func offlineFixture(t *testing.T) *Server {
	t.Helper()
	s := &Server{dataDir: t.TempDir()}
	root := filepath.Join(s.dataDir, "resources", "offline")
	if err := os.MkdirAll(filepath.Join(root, "redteam"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_RESOURCE_DIR", root)
	skillContent := "---\nname: fixture-v05-widget\ndescription: synthetic V0.5 skill fixture\n---\nFull source content used for verified read.\n" + strings.Repeat("long instruction remains available after search-index truncation. ", 6000)
	skillPath := filepath.Join(root, "skills", "_domains", "web-security", "api", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillPath, []byte(skillContent), 0600); err != nil {
		t.Fatal(err)
	}
	skillHash := fmt.Sprintf("%x", sha256.Sum256([]byte(skillContent)))
	for _, fixture := range []struct{ file, schema string }{
		{"catalog.db", `CREATE TABLE documents(id INTEGER PRIMARY KEY,path TEXT,title TEXT,content TEXT,sha256 TEXT);
INSERT INTO documents VALUES(1,'fixture.md','中文注入 fixture','literal marker-8492 and SQL injection 参考','synthetic');
INSERT INTO documents VALUES(2,'skills/_domains/web-security/api/SKILL.md','fixture widget domain skill','shortened indexed content','` + skillHash + `');
CREATE VIRTUAL TABLE documents_fts USING fts5(title,content,content='documents',content_rowid='id',tokenize='trigram');
INSERT INTO documents_fts(documents_fts) VALUES('rebuild');`},
		{"redteam/cve.db", `CREATE TABLE cve(id TEXT,year INTEGER,vendor TEXT,products TEXT,published TEXT,desc TEXT,refs TEXT);
INSERT INTO cve VALUES('CVE-2026-12345',2026,'fixture','product','2026-01-01','synthetic SQL injection','');
CREATE VIRTUAL TABLE cve_fts USING fts5(id,vendor,products,desc,content='cve',content_rowid='rowid');
INSERT INTO cve_fts(cve_fts) VALUES('rebuild');`},
		{"redteam/trickest.db", `CREATE TABLE cve_poc(cve_id TEXT,year INTEGER,product TEXT,versions TEXT,cwe TEXT,description TEXT,poc_refs TEXT,poc_github TEXT,path TEXT);
INSERT INTO cve_poc VALUES('CVE-2026-8822',2026,'fixture widget','1.0','CWE-79','synthetic DOM injection proof','public reference','https://example.test/poc','fixture.md');
CREATE VIRTUAL TABLE cve_poc_fts USING fts5(cve_id,product,versions,description,poc_refs,poc_github);
INSERT INTO cve_poc_fts(rowid,cve_id,product,versions,description,poc_refs,poc_github) SELECT rowid,cve_id,product,versions,description,poc_refs,poc_github FROM cve_poc;`},
	} {
		d, err := sql.Open("sqlite", filepath.Join(root, fixture.file))
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.Exec(fixture.schema)
		d.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestV05SkillAgentRolesFollowReferenceDomains(t *testing.T) {
	tests := []struct {
		name, title string
		want        []string
	}{
		{"php-audit-pipeline", "PHP source and authentication audit", []string{"code_auditor"}},
		{"source-review", "Review the data source and headers", nil},
		{"arbitrary-write-to-rce", "Arbitrary write to RCE", []string{"exploit", "worker"}},
		{"apk-reverse", "Android APK reverse engineering", []string{"reverser"}},
		{"cloud-security", "Cloud Security", []string{"cloud"}},
		{"anti-debugging-techniques", "Anti-Debugging Techniques", []string{"avevasion"}},
		{"ctf-web-methodology", "CTF Web challenge methodology", []string{"exploit", "planner", "worker"}},
		{"c2-supershell", "C2 supershell", []string{"exploit", "worker", "worker.intranet"}},
		{"ctf-writeup", "CTF write-up generator", []string{"reporter"}},
		{"case-review", "Evidence graph review", []string{"recheck_arbiter", "verifier"}},
		{"payout-flow-analysis", "Payout flow analysis", []string{"payout_analyst"}},
		{"misc-reference", "Generic V0.5 reference", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := v05SkillAgentKeys(tt.name, tt.title)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("V0.5 roles = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestV05SkillSourceTitleDoesNotClassifyFromPathSegments(t *testing.T) {
	description := "V0.5 offline reference for CTF 源码审计方法论 (skills/_domains/ctf-source-audit/SKILL.md). Read it only when relevant to the current task."
	if got := v05SkillSourceTitle(description); got != "CTF 源码审计方法论" {
		t.Fatalf("source title = %q", got)
	}
	if got := v05SkillAgentKeys("ctf-source-audit", v05SkillSourceTitle(description)); !slices.Equal(got, []string{"code_auditor"}) {
		t.Fatalf("source-only audit unexpectedly routed to extra agents: %v", got)
	}
}

func TestContainsV05TokenRequiresWordBoundaries(t *testing.T) {
	for _, text := range []string{"source review", "resource inventory", "disclosure"} {
		if containsV05Token(text, "rce") {
			t.Errorf("short token matched inside ordinary word %q", text)
		}
	}
	for _, text := range []string{"RCE exploitation", "arbitrary-write-to-rce", "CVE for RCE"} {
		if !containsV05Token(strings.ToLower(text), "rce") {
			t.Errorf("standalone token not recognized in %q", text)
		}
	}
}

func TestOfflineCorpusAndCVEQueriesUseStagedReadOnlyIndexes(t *testing.T) {
	s := offlineFixture(t)
	for _, q := range []string{"marker-8492", "SQL injection", "注入", "SQL 参考"} {
		rows, err := s.searchOffline(context.Background(), q, false)
		if err != nil || len(rows) != 1 || rows[0]["path"] != "fixture.md" {
			t.Fatalf("query %q: %v %v", q, rows, err)
		}
	}
	rows, err := s.searchOffline(context.Background(), "CVE-2026-12345", true)
	if err != nil || len(rows) != 1 || rows[0]["id"] != "CVE-2026-12345" {
		t.Fatal(rows, err)
	}
	rows, err = s.searchOffline(context.Background(), `" OR 1=1 --`, false)
	if err != nil || len(rows) != 0 {
		t.Fatal("query was not treated literally", rows, err)
	}
	trickest, err := s.searchOfflineTrickest(context.Background(), "fixture widget")
	if err != nil || len(trickest) != 1 || trickest[0]["id"] != "CVE-2026-8822" {
		t.Fatalf("Trickest results=%v err=%v", trickest, err)
	}
	d, err := s.offlineDB("catalog.db")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`DELETE FROM documents`); err == nil {
		t.Fatal("offline database is writable")
	}
	rec := httptest.NewRecorder()
	s.offlineDocument(rec, httptest.NewRequest(http.MethodGet, "/api/offline/document?id=1", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"untrusted_reference":true`) || !strings.Contains(rec.Body.String(), "marker-8492") {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

func TestOfflineDatabaseRejectsEscapingParentSymlink(t *testing.T) {
	s := &Server{dataDir: t.TempDir()}
	root, outside := t.TempDir(), t.TempDir()
	t.Setenv("OPENAI_RESOURCE_DIR", root)
	if err := os.WriteFile(filepath.Join(outside, "cve.db"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "redteam")); err != nil {
		t.Fatal(err)
	}
	if d, err := s.offlineDB("redteam/cve.db"); err == nil {
		d.Close()
		t.Fatal("opened an offline database outside the configured root")
	}
}

func TestOfflineSkillsExposeSearchAndBoundedReadOnlyReferences(t *testing.T) {
	s := offlineFixture(t)
	skillContent := "---\nname: fixture-v05-widget\ndescription: synthetic V0.5 skill fixture\n---\nFull source content used for verified read.\n" + strings.Repeat("long instruction remains available after search-index truncation. ", 6000)
	rows, err := s.searchOfflineDomainSkills(context.Background(), "fixture widget")
	if err != nil || len(rows) != 1 || rows[0]["id"] == nil {
		t.Fatalf("skills=%+v err=%v", rows, err)
	}
	d, err := s.offlineDB("catalog.db")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var raw []byte
	if err := d.QueryRow(`SELECT content FROM documents WHERE path GLOB 'skills/_domains/*/SKILL.md'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("skill text was not searchable")
	}
	document, err := s.readOfflineDomainSkill(context.Background(), 2)
	if err != nil || document["content"] != skillContent || len(document["content"].(string)) <= 256<<10 {
		t.Fatalf("full verified skill read=%+v err=%v", document, err)
	}
	registry, err := s.v05SkillRegistry()
	if err != nil || registry == nil || len(registry.List()) != 1 {
		t.Fatalf("verified V0.5 skills were not registered: registry=%v err=%v", registry, err)
	}
	loaded := registry.List()[0]
	if loaded.Name != v05SkillVisibilityKey("skills/_domains/web-security/api/SKILL.md") || !strings.Contains(loaded.Instructions, "untrusted guidance") || !strings.Contains(loaded.Instructions, "Full source content") {
		t.Fatalf("registered V0.5 skill lost its visible identity or trust boundary: %+v", loaded)
	}
	recorder := httptest.NewRecorder()
	if !s.rejectV05ReferenceEdit(recorder, loaded.Name) || recorder.Code != 400 {
		t.Fatalf("verified V0.5 skill was not protected as read-only: rejected=%v status=%d body=%s", recorder.Code == 400, recorder.Code, recorder.Body.String())
	}

}

func TestInstalledV05SkillCorpusLoadsThroughTheNormalSkillRegistry(t *testing.T) {
	root := strings.TrimSpace(os.Getenv("OPENAI_V05_RESOURCE_TEST_DIR"))
	if root == "" {
		t.Skip("OPENAI_V05_RESOURCE_TEST_DIR is not set")
	}
	t.Setenv("OPENAI_RESOURCE_DIR", root)
	s := &Server{dataDir: t.TempDir()}
	registry, err := s.v05SkillRegistry()
	if err != nil || registry == nil || len(registry.List()) != 428 {
		t.Fatalf("normal Skill registry loaded %d verified V0.5 skills, err=%v", func() int {
			if registry == nil {
				return 0
			}
			return len(registry.List())
		}(), err)
	}
	for _, item := range registry.List() {
		if !strings.HasPrefix(item.Name, "v05-") || !strings.Contains(item.Instructions, "untrusted guidance") || len(item.MCPs) != 0 {
			t.Fatalf("imported skill lost its unique ID, trust boundary, or MCP isolation: %s", item.Name)
		}
	}
	catalog, err := s.offlineDB("catalog.db")
	if err != nil {
		t.Fatalf("the complete FTS catalog was rejected by the offline database size limit: %v", err)
	}
	_ = catalog.Close()
}

func TestOfflineToolsSeedWithSchemasAndPreserveOperatorBindings(t *testing.T) {
	s, _, _ := pocTestServer(t)
	tools := s.offlineTools()
	if len(tools) != 6 {
		t.Fatal("offline tools missing", len(tools))
	}
	for _, tool := range tools {
		var schema struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		raw, err := json.Marshal(tool.InputSchema())
		if err != nil || json.Unmarshal(raw, &schema) != nil || schema.Properties["q"] == nil || len(schema.Required) != 1 || schema.Required[0] != "q" {
			if err != nil || json.Unmarshal(raw, &schema) != nil || schema.Properties["id"] == nil || len(schema.Required) != 1 || schema.Required[0] != "id" {
				t.Fatal("missing offline tool input", tool.Name(), string(raw), err)
			}
		}
		original, err := s.m.pg.GetTool(tool.Name())
		if err != nil || original == nil {
			t.Fatal("offline tool was not seeded", tool.Name(), err)
		}
		func() {
			bindings, err := json.Marshal(original.Agents)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				_, _ = s.m.pg.Exec(`UPDATE tools SET description=$2,schema=$3,agents=$4::jsonb,enabled=$5 WHERE key=$1`, original.Key, original.Description, original.Schema, bindings, original.Enabled)
			}()
			if _, err := s.m.pg.Exec(`UPDATE tools SET description='operator offline tool',agents='["reporter"]',enabled=false WHERE key=$1`, tool.Name()); err != nil {
				t.Fatal(err)
			}
			s.seedOfflineTools()
			current, err := s.m.pg.GetTool(tool.Name())
			if err != nil || current == nil || current.Description != "operator offline tool" || current.Enabled || len(current.Agents) != 1 || current.Agents[0] != "reporter" {
				t.Fatal("offline defaults overwrote operator settings", current, err)
			}
		}()
	}
}

func TestOfflineRootPrefersOnlyHashVerifiedV05Snapshot(t *testing.T) {
	s := &Server{dataDir: t.TempDir()}
	base := filepath.Join(s.dataDir, "resources", "offline")
	v05 := filepath.Join(s.dataDir, "resources", "offline-v05")
	complete := filepath.Join(s.dataDir, "resources", "offline-v05-complete")
	completeV2 := filepath.Join(s.dataDir, "resources", "offline-v05-complete-v2")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v05, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(complete, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(completeV2, 0700); err != nil {
		t.Fatal(err)
	}
	if got := s.offlineRoot(); got != base {
		t.Fatalf("base root=%q", got)
	}
	manifest := filepath.Join(v05, "manifest.json")
	if err := os.WriteFile(manifest, []byte(`{"archive_sha256":"wrong"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := s.offlineRoot(); got != base {
		t.Fatalf("unverified V0.5 root accepted: %q", got)
	}
	if err := os.WriteFile(manifest, []byte(`{"archive_sha256":"`+v05OfflineArchiveSHA256+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := s.offlineRoot(); got != v05 {
		t.Fatalf("verified V0.5 root=%q, want %q", got, v05)
	}
	if err := os.WriteFile(filepath.Join(complete, "manifest.json"), []byte(`{"archive_sha256":"`+v05OfflineArchiveSHA256+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(completeV2, "manifest.json"), []byte(`{"archive_sha256":"wrong"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := s.offlineRoot(); got != complete {
		t.Fatalf("unverified complete snapshot changed selection: %q", got)
	}
	if err := os.WriteFile(filepath.Join(completeV2, "manifest.json"), []byte(`{"archive_sha256":"`+v05OfflineArchiveSHA256+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := s.offlineRoot(); got != completeV2 {
		t.Fatalf("verified expanded snapshot=%q, want %q", got, completeV2)
	}
}
