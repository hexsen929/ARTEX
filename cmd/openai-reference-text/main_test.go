package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hexsen929/openai/references"
)

func TestReferenceTextLiteralDocumentIsReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.yaml")
	content := []byte("value: !include https://example.invalid/private\ncommand: $(touch should-not-exist)\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != string(content) || stderr.Len() != 0 {
		t.Fatalf("literal text changed or diagnostics leaked: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, content) {
		t.Fatalf("input changed: err=%v", err)
	}
}

func TestReferenceTextDOCXPreview(t *testing.T) {
	var document bytes.Buffer
	z := zip.NewWriter(&document)
	parts := map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>人工审阅 fixture</w:t></w:r></w:p></w:body></w:document>`,
	}
	for name, content := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "reference.docx")
	if err := os.WriteFile(path, document.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{path}, &stdout, &stderr); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "人工审阅 fixture" {
		t.Fatalf("unexpected plain text: %q", stdout.String())
	}
}

func TestReferenceTextInvalidInputsWriteNoPreview(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name    string
		content []byte
	}{
		{"unknown.bin", []byte("not an allowed type")},
		{"document.pdf", []byte("%PDF-1.7 synthetic")},
		{"broken.docx", []byte("not a zip")},
		{"nul.txt", []byte("visible\x00hidden")},
		{"utf8.txt", []byte{0xff, 0xfe}},
		{"large.txt", bytes.Repeat([]byte("x"), references.MaxText+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name)
			if err := os.WriteFile(path, tc.content, 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := run([]string{path}, &stdout, &stderr); code != 1 {
				t.Fatalf("code=%d, want processing failure", code)
			}
			if stdout.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("failure must have no preview: stdout=%d stderr=%q", stdout.Len(), stderr.String())
			}
		})
	}
}

func TestReferenceTextRejectsNonregularFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "source.txt")
	if err := os.WriteFile(file, []byte("readable"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, filepath.Join(dir, "missing.txt")} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{path}, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
			t.Fatalf("path=%q code=%d stdout=%q", path, code, stdout.String())
		}
	}
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(dir, "link.txt")
		if err := os.Symlink(file, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{link}, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
			t.Fatalf("code=%d stdout=%q", code, stdout.String())
		}
	})
}

func TestReferenceTextRejectsOversizeUploadBeforeReading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversize.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(references.MaxUpload) + 1); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	if _, err := extractFile(context.Background(), path); !errors.Is(err, references.ErrQuota) {
		t.Fatalf("err=%v, want upload quota", err)
	}
}

func TestReferenceTextCanceledPreviewProducesNoText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	text, err := extractFile(ctx, path)
	if !errors.Is(err, context.Canceled) || text != "" {
		t.Fatalf("canceled extraction: text=%q err=%v", text, err)
	}
}

func TestReferenceTextUsageAndOutputFailure(t *testing.T) {
	for _, args := range [][]string{nil, {"-"}, {"first.txt", "second.txt"}, {"-unknown"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
			t.Fatalf("args=%v code=%d stdout=%q", args, code, stdout.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-h"}, &stdout, &stderr); code != 0 || stdout.Len() != 0 {
		t.Fatalf("help code=%d stdout=%q", code, stdout.String())
	}
	path := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{path}, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("output failure code=%d", code)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
