package report

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
)

func docxFixtureFinding() *db.DBFinding {
	return &db.DBFinding{
		ID:                    123,
		Name:                  "Saved audit <fixture>",
		Severity:              "high",
		VerificationStatus:    db.VerificationUnverified,
		VerificationNote:      "Synthetic record: review required",
		PoELevel:              0,
		EvidenceVersion:       4,
		ReportEvidenceVersion: 3,
		Summary:               "Saved defensive assessment; no new requests",
		Evidence:              "synthetic saved evidence",
		Report:                "## Saved assessment\nHuman review required. ![remote](https://fixture.invalid/image.png)",
		Counterevidence:       "No independent confirmation",
		ConfidenceRationale:   "This is an unverified fixture",
		Status:                db.FindingPending,
		ReportState:           db.FindingReportNone,
		CreatedAt:             time.Unix(100, 0).UTC(),
	}
}

func docxFixtureImage(t *testing.T) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 64, 18))
	for y := 0; y < 18; y++ {
		for x := 0; x < 64; x++ {
			canvas.Set(x, y, color.RGBA{36, 67, 91, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, canvas); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func readDOCXParts(t *testing.T, raw []byte) map[string][]byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	parts := make(map[string][]byte, len(z.File))
	for _, part := range z.File {
		if strings.HasPrefix(part.Name, "/") || strings.Contains(part.Name, "..") || strings.Contains(part.Name, "vba") || strings.HasSuffix(part.Name, ".bin") {
			t.Fatalf("unsafe package part %q", part.Name)
		}
		r, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		parts[part.Name] = body
		if strings.HasSuffix(part.Name, ".xml") || strings.HasSuffix(part.Name, ".rels") {
			d := xml.NewDecoder(bytes.NewReader(body))
			for {
				_, err := d.Token()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("invalid XML in %s: %v", part.Name, err)
				}
			}
		}
		if bytes.Contains(body, []byte(`TargetMode="External"`)) {
			t.Fatalf("external resource in %s", part.Name)
		}
	}
	return parts
}

func TestDOCXPreservesBaseQualityAndSavedText(t *testing.T) {
	f := docxFixtureFinding()
	before := *f
	var out bytes.Buffer
	template := Template{Name: "fixture", Title: "Audit export", Company: "Fixture & Co", Locale: "en", Footer: "Internal <fixture>"}
	if err := WriteDOCX(&out, template, []DocxFinding{{Finding: f}}, time.Unix(0, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	parts := readDOCXParts(t, out.Bytes())
	body := string(parts["word/document.xml"])
	for _, want := range []string{
		"Saved audit &lt;fixture&gt;", "Fixture &amp; Co", "Unverified", "PoE level",
		"no bound traffic evidence", "Synthetic record: review required",
		"The evidence has changed; the detailed report needs updating.",
		"No independent confirmation", "This is an unverified fixture",
		"https://fixture.invalid/image.png", "TOC", "no new tests",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing base report content %q", want)
		}
	}
	if strings.Contains(body, "&lt;w:fldSimple") {
		t.Fatal("unexpected record-supplied field")
	}
	if f.Name != before.Name || f.VerificationStatus != before.VerificationStatus || f.EvidenceVersion != before.EvidenceVersion || f.ReportEvidenceVersion != before.ReportEvidenceVersion {
		t.Fatal("export changed the source finding")
	}
	if !strings.Contains(string(parts["word/footer1.xml"]), "Internal &lt;fixture&gt;") {
		t.Fatal("footer was not XML escaped")
	}
	if len(parts) != 7 {
		t.Fatalf("plain report unexpectedly embeds resources: %d parts", len(parts))
	}
}

func TestDOCXEmbedsOnlySuppliedValidatedImages(t *testing.T) {
	picture := docxFixtureImage(t)
	var out bytes.Buffer
	template := Template{Name: "fixture", Locale: "zh-CN", Logo: base64.StdEncoding.EncodeToString(picture)}
	if err := WriteDOCX(&out, template, []DocxFinding{{Finding: docxFixtureFinding(), Images: []ReportImage{{Data: picture, Caption: "Saved & reviewed"}}}}, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	parts := readDOCXParts(t, out.Bytes())
	for _, name := range []string{"word/media/image1.png", "word/media/image2.png"} {
		if !bytes.Equal(parts[name], picture) {
			t.Errorf("missing supplied image %s", name)
		}
	}
	if !strings.Contains(string(parts["word/document.xml"]), "Saved &amp; reviewed") {
		t.Fatal("image caption missing or unescaped")
	}
	if !strings.Contains(string(parts["word/_rels/document.xml.rels"]), `Target="media/image2.png"`) {
		t.Fatal("missing internal image relationship")
	}
}

func TestDOCXRejectsInvalidInputsBeforeWriting(t *testing.T) {
	valid := Template{Name: "fixture"}
	cases := []struct {
		name     string
		template Template
		items    []DocxFinding
	}{
		{"missing name", Template{}, nil},
		{"invalid template control", Template{Name: "fixture", Company: "bad\x01"}, nil},
		{"unsupported locale", Template{Name: "fixture", Locale: "unsupported"}, nil},
		{"remote logo", Template{Name: "fixture", Logo: "https://fixture.invalid/logo.png"}, nil},
		{"non image logo", Template{Name: "fixture", Logo: base64.StdEncoding.EncodeToString([]byte("<svg/>"))}, nil},
		{"nil record", valid, []DocxFinding{{}}},
		{"invalid ID", valid, []DocxFinding{{Finding: &db.DBFinding{}}}},
		{"duplicate IDs", valid, []DocxFinding{{Finding: docxFixtureFinding()}, {Finding: docxFixtureFinding()}}},
		{"invalid saved text", valid, []DocxFinding{{Finding: &db.DBFinding{ID: 1, Summary: "bad\x00"}}}},
		{"oversize text", valid, []DocxFinding{{Finding: &db.DBFinding{ID: 1, Summary: strings.Repeat("a", docxMaxText+1)}}}},
		{"bad image", valid, []DocxFinding{{Finding: docxFixtureFinding(), Images: []ReportImage{{Data: []byte("not an image")}}}}},
		{"invalid caption", valid, []DocxFinding{{Finding: docxFixtureFinding(), Images: []ReportImage{{Data: docxFixtureImage(t), Caption: "bad\x00"}}}}},
		{"too many images", valid, []DocxFinding{{Finding: docxFixtureFinding(), Images: make([]ReportImage, docxMaxImages+1)}}},
		{"too many records", valid, make([]DocxFinding, MaxDOCXFindings+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := WriteDOCX(&out, tc.template, tc.items, time.Unix(0, 0)); err == nil {
				t.Fatal("invalid input was accepted")
			}
			if out.Len() != 0 {
				t.Fatal("validation failure wrote a partial report")
			}
		})
	}
}

func TestDOCXDeterministicAndDoesNotReorderCaller(t *testing.T) {
	first, second := docxFixtureFinding(), docxFixtureFinding()
	second.ID, second.Severity = 456, "critical"
	items := []DocxFinding{{Finding: first}, {Finding: second}}
	var a, b bytes.Buffer
	for _, dst := range []*bytes.Buffer{&a, &b} {
		if err := WriteDOCX(dst, Template{Name: "fixture"}, items, time.Unix(0, 0).UTC()); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("same saved records did not produce a stable archive")
	}
	if items[0].Finding != first || items[1].Finding != second {
		t.Fatal("export reordered caller input")
	}
}

func TestDOCXUntrustedNarrativeCannotCreateFieldsOrRelationships(t *testing.T) {
	f := docxFixtureFinding()
	f.Report = `</w:t><w:fldSimple w:instr="INCLUDETEXT https://fixture.invalid/private"/><w:t>` + "\n" +
		`![external](file:///fixture/private.png)` + "\n" +
		`<script>synthetic text</script>`
	var out bytes.Buffer
	if err := WriteDOCX(&out, Template{Name: "fixture"}, []DocxFinding{{Finding: f}}, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	parts := readDOCXParts(t, out.Bytes())
	body := string(parts["word/document.xml"])
	if strings.Contains(body, `<w:fldSimple w:instr="INCLUDETEXT`) || strings.Contains(body, `<script>`) {
		t.Fatal("record text became an OOXML field or unescaped markup")
	}
	for _, want := range []string{"INCLUDETEXT", "file:///fixture/private.png", "&lt;script&gt;synthetic text&lt;/script&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("inert saved text was lost: %s", want)
		}
	}
	if len(parts) != 7 {
		t.Fatalf("saved links caused resources to be embedded: %d parts", len(parts))
	}
}

func TestDOCXPreservesVerificationVocabulary(t *testing.T) {
	for _, state := range []string{db.VerificationVerified, db.VerificationUnverified, db.VerificationBlocked, db.VerificationNotAssessed, db.VerificationFalsePositive} {
		t.Run(state, func(t *testing.T) {
			f := docxFixtureFinding()
			f.VerificationStatus = state
			var out bytes.Buffer
			if err := WriteDOCX(&out, Template{Name: "fixture"}, []DocxFinding{{Finding: f}}, time.Unix(0, 0)); err != nil {
				t.Fatal(err)
			}
			body := string(readDOCXParts(t, out.Bytes())["word/document.xml"])
			if !strings.Contains(body, "Verification**: "+verificationLabel(state)) {
				t.Fatalf("base verification state %s lost from DOCX", state)
			}
			if f.VerificationStatus != state {
				t.Fatal("export mutated verification")
			}
		})
	}
}

func TestDOCXRejectsLineAndBindingExpansionBeforeWriting(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*db.DBFinding)
	}{
		{"LF dense evidence", func(f *db.DBFinding) { f.Evidence = strings.Repeat("\n", docxMaxLines) }},
		{"CR dense narrative", func(f *db.DBFinding) { f.Report = strings.Repeat("\r", docxMaxLines) }},
		{"too many bindings", func(f *db.DBFinding) {
			f.TrafficBindings = make([]db.FindingTrafficBinding, docxMaxBindings+1)
		}},
		{"oversized binding note", func(f *db.DBFinding) {
			f.TrafficBindings = []db.FindingTrafficBinding{{Note: strings.Repeat("n", docxMaxText+1)}}
		}},
		{"oversized binding URL", func(f *db.DBFinding) {
			f.TrafficBindings = []db.FindingTrafficBinding{{Snapshot: db.TrafficEvidenceSnapshot{URL: strings.Repeat("u", docxMaxText+1)}}}
		}},
		{"line dense binding metadata", func(f *db.DBFinding) {
			f.TrafficBindings = []db.FindingTrafficBinding{{Note: strings.Repeat("\r\n", docxMaxLines)}}
		}},
		{"invalid binding text", func(f *db.DBFinding) {
			f.TrafficBindings = []db.FindingTrafficBinding{{Note: "invalid\x00metadata"}}
		}},
		{"binding metadata shares text budget", func(f *db.DBFinding) {
			f.Summary = strings.Repeat("s", docxMaxText/2)
			f.TrafficBindings = []db.FindingTrafficBinding{{Note: strings.Repeat("n", docxMaxText/2)}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := docxFixtureFinding()
			tc.mutate(f)
			var out bytes.Buffer
			err := WriteDOCX(&out, Template{Name: "fixture"}, []DocxFinding{{Finding: f}}, time.Unix(0, 0))
			if !errors.Is(err, errDOCXSize) {
				t.Fatalf("expected preflight size rejection, got %v", err)
			}
			if out.Len() != 0 {
				t.Fatal("preflight rejection wrote output")
			}
		})
	}

	t.Run("bindings across all records", func(t *testing.T) {
		a, b := docxFixtureFinding(), docxFixtureFinding()
		b.ID++
		a.TrafficBindings = make([]db.FindingTrafficBinding, docxMaxBindings/2+1)
		b.TrafficBindings = make([]db.FindingTrafficBinding, docxMaxBindings/2)
		var out bytes.Buffer
		if err := WriteDOCX(&out, Template{Name: "fixture"}, []DocxFinding{{Finding: a}, {Finding: b}}, time.Unix(0, 0)); !errors.Is(err, errDOCXSize) {
			t.Fatalf("expected report-wide binding cap, got %v", err)
		}
		if out.Len() != 0 {
			t.Fatal("binding rejection wrote output")
		}
	})
}

func TestDOCXStreamingXMLBudgetStopsBeforeExpansion(t *testing.T) {
	d := &docxDocument{}
	d.writeXML(strings.Repeat("x", docxMaxBodyXML-128))
	if d.err != nil {
		t.Fatal(d.err)
	}
	// Escaping would enlarge the input fivefold. The bounded writer stops
	// during the escape, rather than allocating the full escaped paragraph.
	d.paragraph("Normal", strings.Repeat("&", 100))
	if !errors.Is(d.err, errDOCXSize) {
		t.Fatalf("expected incremental XML rejection, got %v", d.err)
	}
	if d.body.Len() > docxMaxBodyXML {
		t.Fatal("XML budget was exceeded before rejection")
	}
	before := d.body.Len()
	d.paragraph("Normal", "must not be appended")
	d.table([][2]string{{"ignored", "ignored"}})
	d.markdown(strings.Repeat("line\n", 1000))
	if d.body.Len() != before {
		t.Fatal("rendering continued after its budget failed")
	}
	var out bytes.Buffer
	if err := d.writeZIP(&out, "fixture"); !errors.Is(err, errDOCXSize) || out.Len() != 0 {
		t.Fatalf("budget failure produced an archive: error=%v bytes=%d", err, out.Len())
	}
}

func TestDOCXLineIterationPreservesBreaksAndStopsEarly(t *testing.T) {
	var lines []string
	forWordLines("one\r\ntwo\rthree\n", func(s string) bool {
		lines = append(lines, s)
		return true
	})
	if strings.Join(lines, "|") != "one|two|three|" {
		t.Fatalf("incorrect line normalization: %#v", lines)
	}
	visits := 0
	forWordLines(strings.Repeat("\n", docxMaxLines), func(string) bool {
		visits++
		return false
	})
	if visits != 1 {
		t.Fatalf("iterator ignored its stop condition: %d visits", visits)
	}
}

type failingDOCXWriter struct{ err error }

func (w failingDOCXWriter) Write([]byte) (int, error) { return 0, w.err }

func TestDOCXReturnsWriterFailures(t *testing.T) {
	want := errors.New("synthetic writer failure")
	if err := WriteDOCX(failingDOCXWriter{want}, Template{Name: "fixture"}, nil, time.Unix(0, 0)); !errors.Is(err, want) {
		t.Fatalf("got %v, want writer error", err)
	}
	if err := WriteDOCX(nil, Template{Name: "fixture"}, nil, time.Unix(0, 0)); err == nil {
		t.Fatal("nil writer was accepted")
	}
}
