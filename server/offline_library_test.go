package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	for _, fixture := range []struct{ file, schema string }{
		{"catalog.db", `CREATE TABLE documents(id INTEGER PRIMARY KEY,path TEXT,title TEXT,content TEXT,sha256 TEXT);
INSERT INTO documents VALUES(1,'fixture.md','中文注入 fixture','literal marker-8492 and SQL injection 参考','synthetic');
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

func TestOfflineToolsSeedWithSchemasAndPreserveOperatorBindings(t *testing.T) {
	s, _, _ := pocTestServer(t)
	tools := s.offlineTools()
	if len(tools) != 3 {
		t.Fatal("offline tools missing", len(tools))
	}
	for _, tool := range tools {
		var schema struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		raw, err := json.Marshal(tool.InputSchema())
		if err != nil || json.Unmarshal(raw, &schema) != nil || schema.Properties["q"] == nil || len(schema.Required) != 1 || schema.Required[0] != "q" {
			t.Fatal("missing query input", string(raw), err)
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
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v05, 0700); err != nil {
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
}
