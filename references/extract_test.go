package references

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
)

const testContentTypes = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`

type testPart struct {
	name string
	body string
	mode os.FileMode
}

func zipFixture(t *testing.T, parts ...testPart) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, part := range parts {
		h := &zip.FileHeader{Name: part.name, Method: zip.Deflate}
		if part.mode != 0 {
			h.SetMode(part.mode)
		}
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(part.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func docxFixture(t *testing.T, body string, extras ...testPart) []byte {
	t.Helper()
	parts := []testPart{
		{name: "[Content_Types].xml", body: testContentTypes},
		{name: "word/document.xml", body: `<w:document xmlns:w="` + wordNamespace + `"><w:body>` + body + `</w:body></w:document>`},
	}
	return zipFixture(t, append(parts, extras...)...)
}

func TestLiteralTextFormats(t *testing.T) {
	cases := []struct{ filename, text string }{
		{"memo.txt", "Read this reference.\n第二行\n"},
		{"memo.md", "# Notes\n[link](https://example.invalid/)"},
		{"memo.markdown", "<script>doNotExecute()</script>"},
		{"data.csv", "name,value\nentry,=1+1\n"},
		{"data.json", `{"example":"unchanged"}`},
		{"data.yaml", "!!python/object/apply:os.system [echo not executed]"},
		{"data.yml", "include: https://example.invalid/must-not-fetch"},
		{"说明.TXT", "UPPERCASE extension"},
	}
	for _, tc := range cases {
		t.Run(tc.filename, func(t *testing.T) {
			got, err := Extract(context.Background(), tc.filename, []byte(tc.text))
			if err != nil || got != tc.text {
				t.Fatalf("Extract()=%q, %v; want unchanged literal text", got, err)
			}
		})
	}
}

func TestFilenameAndTextValidation(t *testing.T) {
	for _, name := range []string{"", "../note.txt", "/tmp/note.txt", `C:\note.txt`, `folder\note.txt`, "x\x00.txt", "x\n.txt", " x.txt", "x.txt ", strings.Repeat("x", 241) + ".txt", string([]byte{0xff}) + ".txt"} {
		t.Run(name, func(t *testing.T) {
			if _, err := Extract(context.Background(), name, []byte("text")); !errors.Is(err, ErrInput) {
				t.Fatalf("filename %q accepted: %v", name, err)
			}
		})
	}
	for _, raw := range [][]byte{nil, []byte("\t \n"), {0xff, 0xfe}, []byte("text\x00hidden")} {
		if _, err := Extract(context.Background(), "memo.txt", raw); !errors.Is(err, ErrInput) {
			t.Fatalf("invalid text accepted: %v", err)
		}
	}
	if !ValidText("正文", len("正文")) || ValidText("正文", len("正文")-1) || ValidText("a", -1) {
		t.Fatal("text validation must use UTF-8 byte limits")
	}
}

func TestUnsupportedFormatsNeverUseExternalPrograms(t *testing.T) {
	// A PDF is rejected even when PATH has a parser available on the machine.
	// The package has no process or filesystem extraction path.
	for _, name := range []string{"sample.pdf", "sample.doc", "sample.docm", "sample.html", "sample.bin"} {
		if _, err := Extract(context.Background(), name, []byte("fixture")); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestInputAndExtractedTextLimits(t *testing.T) {
	if _, err := Extract(context.Background(), "memo.txt", bytes.Repeat([]byte{'a'}, MaxText+1)); !errors.Is(err, ErrQuota) {
		t.Fatalf("plain text overflow: %v", err)
	}
	if _, err := Extract(context.Background(), "memo.docx", make([]byte, MaxUpload+1)); !errors.Is(err, ErrQuota) {
		t.Fatalf("upload overflow: %v", err)
	}
	raw := docxFixture(t, `<w:p><w:r><w:t>`+strings.Repeat("x", MaxText+1)+`</w:t></w:r></w:p>`)
	if len(raw) >= MaxUpload {
		t.Fatal("fixture should demonstrate compressed expansion")
	}
	if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrQuota) {
		t.Fatalf("extracted text overflow: %v", err)
	}
	raw = docxFixture(t, strings.Repeat(" ", maxDocumentXMLBytes+1))
	if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrQuota) {
		t.Fatalf("document decompression overflow: %v", err)
	}
}

func TestDOCXTextAndIgnoredExternalRelationships(t *testing.T) {
	// Relationships contain deliberately malformed XML. Extraction must not
	// parse them or resolve either the HTTP or file URI.
	raw := docxFixture(t,
		`<w:p><w:r><w:t>Hello &amp; 世界</w:t><w:tab/><w:t>next</w:t><w:br/><w:t>line</w:t></w:r></w:p><w:p><w:hyperlink xmlns:r="urn:rel" r:id="external"><w:r><w:t>visible label</w:t></w:r></w:hyperlink></w:p>`,
		testPart{name: "word/_rels/document.xml.rels", body: `<Relations><External Target="https://example.invalid/"> file:///private/never-read`},
	)
	got, err := Extract(context.Background(), "memo.docx", raw)
	if err != nil || got != "Hello & 世界\tnext\nline\nvisible label\n" {
		t.Fatalf("Extract()=%q, %v", got, err)
	}
}

func TestDOCXStrictWordNamespace(t *testing.T) {
	raw := zipFixture(t,
		testPart{name: "[Content_Types].xml", body: testContentTypes},
		testPart{name: "word/document.xml", body: `<w:document xmlns:w="` + strictWordNamespace + `"><w:body><w:p><w:r><w:t>strict</w:t></w:r></w:p></w:body></w:document>`},
	)
	got, err := Extract(context.Background(), "memo.docx", raw)
	if err != nil || got != "strict\n" {
		t.Fatalf("strict DOCX: %q %v", got, err)
	}
}

func TestDOCXArchiveRejections(t *testing.T) {
	goodBody := `<w:p><w:r><w:t>fixture</w:t></w:r></w:p>`
	cases := []struct {
		name  string
		extra testPart
		want  error
	}{
		{"traversal", testPart{name: "../outside", body: "fixture"}, ErrInput},
		{"absolute", testPart{name: "/outside", body: "fixture"}, ErrInput},
		{"backslash", testPart{name: `word\outside`, body: "fixture"}, ErrInput},
		{"duplicate-document", testPart{name: "word/document.xml", body: "fixture"}, ErrInput},
		{"case-collision", testPart{name: "WORD/document.xml", body: "fixture"}, ErrInput},
		{"symlink", testPart{name: "word/link", body: "../../outside", mode: os.ModeSymlink | 0777}, ErrInput},
		{"macro", testPart{name: "word/vbaProject.bin", body: "fixture"}, ErrActiveContent},
		{"active-x", testPart{name: "word/activeX/control.xml", body: "fixture"}, ErrActiveContent},
		{"embedded-object", testPart{name: "word/embeddings/oleObject.bin", body: "fixture"}, ErrActiveContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Extract(context.Background(), "memo.docx", docxFixture(t, goodBody, tc.extra))
			if !errors.Is(err, tc.want) {
				t.Fatalf("error=%v want %v", err, tc.want)
			}
		})
	}
	for _, raw := range [][]byte{[]byte("not a zip"), zipFixture(t, testPart{name: "word/document.xml", body: goodBody})} {
		if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrInput) {
			t.Fatalf("malformed package accepted: %v", err)
		}
	}
}

func TestDOCXActiveXMLAndMacroContentTypes(t *testing.T) {
	for _, tag := range []string{"altChunk", "object", "control", "fldSimple", "fldChar", "instrText"} {
		t.Run(tag, func(t *testing.T) {
			raw := docxFixture(t, `<w:p><w:`+tag+`/><w:r><w:t>visible</w:t></w:r></w:p>`)
			if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrActiveContent) {
				t.Fatalf("active tag %s accepted: %v", tag, err)
			}
		})
	}
	macroTypes := strings.Replace(testContentTypes, wordMainType, "application/vnd.ms-word.document.macroEnabled.main+xml", 1)
	raw := zipFixture(t,
		testPart{name: "[Content_Types].xml", body: macroTypes},
		testPart{name: "word/document.xml", body: "unused"},
	)
	if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrActiveContent) {
		t.Fatalf("macro-enabled content type accepted: %v", err)
	}
	for _, prefix := range []string{`<!DOCTYPE w:document [<!ENTITY x SYSTEM "file:///must-not-read">]>`, `<?process external?>`} {
		raw := zipFixture(t,
			testPart{name: "[Content_Types].xml", body: testContentTypes},
			testPart{name: "word/document.xml", body: prefix + `<w:document xmlns:w="` + wordNamespace + `"><w:body><w:p><w:r><w:t>safe</w:t></w:r></w:p></w:body></w:document>`},
		)
		if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrActiveContent) {
			t.Fatalf("directive/processing instruction accepted: %v", err)
		}
	}
}

func TestDOCXArchiveAndXMLResourceLimits(t *testing.T) {
	parts := make([]testPart, maxArchiveEntries+1)
	for i := range parts {
		parts[i] = testPart{name: strings.Repeat("x", i+1), body: ""}
	}
	if _, err := Extract(context.Background(), "memo.docx", zipFixture(t, parts...)); !errors.Is(err, ErrQuota) {
		t.Fatalf("too many archive entries: %v", err)
	}
	deep := strings.Repeat("<w:r>", maxXMLDepth) + "<w:t>text</w:t>" + strings.Repeat("</w:r>", maxXMLDepth)
	if _, err := Extract(context.Background(), "memo.docx", docxFixture(t, deep)); !errors.Is(err, ErrQuota) {
		t.Fatalf("XML depth overflow: %v", err)
	}
	// Alter only a central-directory size field. Reject the declared package
	// expansion before opening or allocating a decompressor for that entry.
	raw := docxFixture(t, `<w:p><w:r><w:t>safe</w:t></w:r></w:p>`)
	i := bytes.Index(raw, []byte{'P', 'K', 1, 2})
	if i < 0 {
		t.Fatal("central directory not found")
	}
	binary.LittleEndian.PutUint32(raw[i+24:i+28], maxArchiveBytes+1)
	if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrQuota) {
		t.Fatalf("declared expansion overflow: %v", err)
	}
	// A forged low EOCD count must not evade the actual central-header cap or
	// induce archive/zip to allocate an unexpectedly large File slice.
	raw = docxFixture(t, `<w:p><w:r><w:t>safe</w:t></w:r></w:p>`)
	i = bytes.LastIndex(raw, []byte{'P', 'K', 5, 6})
	if i < 0 {
		t.Fatal("EOCD not found")
	}
	binary.LittleEndian.PutUint16(raw[i+8:i+10], 0)
	binary.LittleEndian.PutUint16(raw[i+10:i+12], 0)
	if _, err := Extract(context.Background(), "memo.docx", raw); !errors.Is(err, ErrInput) {
		t.Fatalf("forged directory count accepted: %v", err)
	}
}

func TestDOCXMalformedXML(t *testing.T) {
	for _, body := range []string{
		`<w:p><w:t>unclosed`,
		`<w:p><w:t>&unknown;</w:t></w:p>`,
		`<w:p><w:t>` + string([]byte{0xff}) + `</w:t></w:p>`,
		`<w:p><w:t>left<w:t>nested</w:t></w:t></w:p>`,
	} {
		if _, err := Extract(context.Background(), "memo.docx", docxFixture(t, body)); !errors.Is(err, ErrInput) {
			t.Fatalf("malformed XML accepted: %v", err)
		}
	}
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Extract(ctx, "memo.txt", []byte("safe")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
	if _, err := Extract(nil, "memo.txt", []byte("safe")); !errors.Is(err, ErrInput) {
		t.Fatalf("nil context: %v", err)
	}
	reader := &contextReader{ctx: ctx, r: strings.NewReader("not read")}
	if _, err := reader.Read(make([]byte, 16)); !errors.Is(err, context.Canceled) {
		t.Fatalf("read ignored cancellation: %v", err)
	}
}
