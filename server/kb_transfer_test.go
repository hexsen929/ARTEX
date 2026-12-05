package server

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/kb"
)

func TestKBRemoteURLValidation(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1/api/kb/export", "http://192.0.2.1/api/kb/export", "https://user:pass@example.com/api/kb/export", "https://example.com/api/kb/export?token=x", "https://example.com/api/kb/export#fragment"} {
		if _, err := kbRemoteURL(raw); err == nil {
			t.Errorf("accepted unsafe URL %q", raw)
		}
	}
	u, err := kbRemoteURL("https://kb.example.invalid/base")
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "kb.example.invalid" || u.Path != "/base/api/kb/export" {
		t.Fatalf("unexpected export endpoint: %s", u)
	}
}

func TestKBTransferIsTolerantBoundedAndKeepsOriginalIssueIndices(t *testing.T) {
	entries := []any{}
	for i := range 201 {
		entries = append(entries, kb.Entry{Code: fmt.Sprintf("fixture-%d", i), Title: "fixture", Category: "protocol", Content: "reference"})
	}
	entries = append(entries,
		map[string]any{"code": "malformed", "title": 17},
		kb.Entry{Code: "fixture-0", Title: "duplicate across batches", Category: "protocol"},
		kb.Entry{Code: "bad-category", Title: "bad category", Category: "not-supported"},
		kb.Entry{Code: "tail", Title: "last valid reference", Category: "protocol"},
	)
	raw, err := json.Marshal(map[string]any{"format": "openai-kb-v1", "entries": entries})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	report, err := decodeKBTransferWithImporter(strings.NewReader(string(raw)), true, func(batch []kb.Entry) (db.KBImportReport, error) {
		calls++
		out := db.KBImportReport{}
		if len(batch) > 200 {
			t.Fatal("unbounded import batch", len(batch))
		}
		for i, e := range batch {
			if err := e.Validate(); err != nil {
				out.Invalid++
				out.Errors = append(out.Errors, db.KBImportIssue{Index: i, Code: e.Code, Error: err.Error()})
				continue
			}
			out.Imported++
		}
		return out, nil
	})
	if err != nil || calls != 2 || !report.DryRun || report.Imported != 202 || report.Existing != 1 || report.Invalid != 2 {
		t.Fatal(calls, report, err)
	}
	if len(report.Errors) != 2 || report.Errors[0].Index != 201 || report.Errors[1].Index != 203 {
		t.Fatal("source record indices lost", report.Errors)
	}
}

func TestKBTransferRejectsMalformedEnvelope(t *testing.T) {
	for _, payload := range []string{`null`, `17`, `{}`, `{"entries":{}}`, `{"entries":[],"entries":[]}`, `{"entries":[]} {}`, `{"entries":[{"title":"incomplete"}`} {
		if _, err := decodeKBTransferWithImporter(strings.NewReader(payload), false, func([]kb.Entry) (db.KBImportReport, error) { return db.KBImportReport{}, nil }); err == nil {
			t.Errorf("accepted malformed transfer %q", payload)
		}
	}
}

func TestKBTransferArrayAndObjectHaveIdenticalBatchedResults(t *testing.T) {
	entries := []any{}
	for i := range 205 {
		entries = append(entries, kb.Entry{Code: fmt.Sprintf("array-%d", i), Title: "fixture", Category: "protocol", Content: strings.Repeat("x", 90<<10)})
	}
	entries = append(entries, kb.Entry{Code: "array-0", Title: "duplicate", Category: "protocol"}, map[string]any{"title": 12})
	array, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(array) <= 16<<20 {
		t.Fatal("fixture must exercise the large-file frontend route")
	}
	object, err := json.Marshal(map[string]any{"schema": "openai-kb-export", "version": 1, "entries": entries})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{array, object} {
		calls := 0
		report, err := decodeKBTransferWithImporter(strings.NewReader(string(raw)), true, func(batch []kb.Entry) (db.KBImportReport, error) {
			calls++
			if len(batch) > 200 {
				t.Fatal("unbounded batch", len(batch))
			}
			return db.KBImportReport{Imported: len(batch)}, nil
		})
		if err != nil || calls != 2 || report.Imported != 205 || report.Existing != 1 || report.Invalid != 1 || len(report.Errors) != 1 || report.Errors[0].Index != 206 {
			t.Fatal(calls, report, err)
		}
	}
	if report, err := decodeKBTransferWithImporter(strings.NewReader(`[]`), false, func([]kb.Entry) (db.KBImportReport, error) {
		t.Fatal("empty array imported a batch")
		return db.KBImportReport{}, nil
	}); err != nil || report.Imported != 0 {
		t.Fatal(report, err)
	}
}
func TestKBPublicIPRejectsPrivateAndReservedAddresses(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "::1", "fc00::1", "fe80::1", "224.0.0.1"} {
		if kbPublicIP(net.ParseIP(raw)) {
			t.Errorf("allowed private/reserved address %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !kbPublicIP(net.ParseIP(raw)) {
			t.Errorf("rejected public address %s", raw)
		}
	}
}
func TestKBBackupNameIsConfined(t *testing.T) {
	if !kbBackupName.MatchString("kb-20261202T010203000-ab12.json") {
		t.Fatal("expected generated backup name")
	}
	for _, name := range []string{"../kb-20261202T010203000-ab12.json", "kb-x.json", "kb-20261202T010203000-ab12.json/extra"} {
		if kbBackupName.MatchString(name) {
			t.Errorf("accepted path-like backup name %q", name)
		}
	}
	if _, err := url.Parse("https://example.invalid"); err != nil {
		t.Fatal(err)
	}
}
