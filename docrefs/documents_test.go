package docrefs

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReferenceExtractionAndChunkLimits(t *testing.T) {
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	parts := map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"word/document.xml":   `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>接口权限 &amp; evidence</w:t></w:r></w:p></w:body></w:document>`,
	}
	for name, text := range parts {
		f, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	text, err := Extract(t.Context(), "guide.docx", raw.Bytes(), nil)
	if err != nil || !strings.Contains(text, "接口权限 & evidence") {
		t.Fatal(text, err)
	}
	chunks, err := Chunk(strings.Repeat("字", 3000))
	if err != nil || len(chunks) != 4 {
		t.Fatal(len(chunks), err)
	}
	if _, err = Extract(t.Context(), "guide.txt", bytes.Repeat([]byte("A"), MaxText+1), nil); !errors.Is(err, ErrQuota) {
		t.Fatal("text cap", err)
	}
	if _, err = Extract(t.Context(), "guide.txt", []byte{'a', 0, 'b'}, nil); !errors.Is(err, ErrInput) {
		t.Fatal("NUL accepted", err)
	}
	if _, err = Chunk(strings.Repeat("a", MaxText)); !errors.Is(err, ErrQuota) {
		t.Fatal("chunk budget", err)
	}
}
func TestReferencePDFAdapterRequiresHostConverter(t *testing.T) {
	if _, err := Extract(t.Context(), "fixture.pdf", []byte("%PDF-fixture"), nil); !errors.Is(err, ErrPDFUnavailable) {
		t.Fatal(err)
	}
	calls := 0
	converter := func(context.Context, []byte) (string, error) { calls++; return "synthetic PDF text", nil }
	if _, err := Extract(t.Context(), "../fixture.pdf", nil, converter); err == nil || calls != 0 {
		t.Fatal("unsafe filename reached converter")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Extract(ctx, "fixture.pdf", nil, converter); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatal("canceled conversion", err)
	}
	if text, err := Extract(t.Context(), "fixture.pdf", nil, converter); err != nil || text != "synthetic PDF text" || calls != 1 {
		t.Fatal(text, err, calls)
	}
}
func TestReferenceEmbeddingResponseValidationAndRedirectRefusal(t *testing.T) {
	var mode atomic.Int32
	var calls atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/embeddings" {
			t.Error("redirect followed or endpoint changed")
			http.Error(w, "bad", 400)
			return
		}
		switch mode.Load() {
		case 1:
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 0, "embedding": []float32{1, 0}}, map[string]any{"index": 0, "embedding": []float32{0, 1}}}})
			return
		case 2:
			w.Header().Set("Location", "/forbidden")
			w.WriteHeader(302)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 1, "embedding": []float32{0, 1}}, map[string]any{"index": 0, "embedding": []float32{1, 0}}}})
	}))
	defer service.Close()
	config := Config{Enabled: true, BaseURL: service.URL, Model: "fixture", Dimension: 2}
	vectors, err := Embed(t.Context(), config, []string{"one", "two"}, service.Client())
	if err != nil || vectors[0][0] != 1 || vectors[1][1] != 1 {
		t.Fatal(vectors, err)
	}
	mode.Store(1)
	if _, err = Embed(t.Context(), config, []string{"one", "two"}, service.Client()); err == nil {
		t.Fatal("duplicate indices accepted")
	}
	mode.Store(2)
	before := calls.Load()
	if _, err = Embed(t.Context(), config, []string{"one", "two"}, service.Client()); err == nil || calls.Load() != before+1 {
		t.Fatal("redirect accepted", err)
	}
	if _, err = Embed(t.Context(), config, []string{"one"}, nil); err == nil {
		t.Fatal("missing guarded client accepted")
	}
}
