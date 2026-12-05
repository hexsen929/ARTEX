package report

// A read-only OOXML renderer for saved audit records. It does not access files,
// fetch URLs, run a model or dispatch work. The existing Markdown renderer owns
// the meaning of verification, proof strength and evidence versions.

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hexsen929/openai/db"
)

const (
	MaxDOCXFindings   = 100
	docxMaxText       = 2 << 20
	docxMaxImages     = 20
	docxMaxImageBytes = 32 << 20
	docxMaxXML        = 16 << 20
	docxMaxBodyXML    = docxMaxXML - 4096 // reserve the document root and section properties
	docxMaxLines      = 20000
	docxMaxBindings   = 1000
)

var errDOCXSize = errors.New("report exceeds its text, line, binding or XML limit")

// Template contains display metadata only. Logo is base64 PNG/JPEG data, never
// a filesystem path or URL. Locale changes fixed headings, not saved evidence.
type Template struct {
	ID        int64  `json:"id"`
	Version   int64  `json:"version"`
	Name      string `json:"name"`
	Title     string `json:"title"`
	Company   string `json:"company"`
	Client    string `json:"client"`
	Project   string `json:"project"`
	Personnel string `json:"personnel"`
	Locale    string `json:"locale"`
	Footer    string `json:"footer"`
	Logo      string `json:"logo"`
}

type ReportImage struct {
	Data    []byte
	Caption string
}

// DocxFinding contains a caller-authorized saved record. The renderer does not
// infer ownership, change verification, or turn an unverified record into proof.
type DocxFinding struct {
	Finding *db.DBFinding
	Images  []ReportImage
}

func validWordText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\t' && r != '\n' && r != '\r' && (r < 0x20 || r == 0xfffe || r == 0xffff) {
			return false
		}
	}
	return true
}

func (t Template) Validate() error {
	fields := []struct {
		text string
		max  int
	}{{t.Name, 120}, {t.Title, 240}, {t.Company, 240}, {t.Client, 240}, {t.Project, 240}, {t.Personnel, 2000}, {t.Footer, 500}}
	if strings.TrimSpace(t.Name) == "" {
		return errors.New("report template name is required")
	}
	for _, f := range fields {
		if len(f.text) > f.max || !validWordText(f.text) {
			return errors.New("report template text is invalid or too long")
		}
	}
	switch t.Locale {
	case "", "en", "en-US", "zh-CN", "zh-TW", "tr", "vi":
	default:
		return errors.New("unsupported report locale")
	}
	if t.Logo != "" {
		if len(t.Logo) > 360000 {
			return errors.New("report logo exceeds 256 KiB")
		}
		raw, err := base64.StdEncoding.DecodeString(t.Logo)
		if err != nil || len(raw) > 256<<10 {
			return errors.New("invalid report logo encoding")
		}
		if _, _, _, err = docxPictureInfo(raw); err != nil {
			return err
		}
	}
	return nil
}

func docxPictureInfo(raw []byte) (int, int, string, error) {
	if len(raw) == 0 || len(raw) > 3<<20 {
		return 0, 0, "", errors.New("report image is empty or exceeds 3 MiB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8000 || cfg.Height > 8000 || int64(cfg.Width)*int64(cfg.Height) > 16000000 {
		return 0, 0, "", errors.New("report image must be a PNG or JPEG of at most 8000 pixels per side and 16 megapixels")
	}
	// Decode the bounded image too: a valid header with truncated pixels is not
	// enough to insert an unreadable image into a deliverable.
	if _, _, err = image.Decode(bytes.NewReader(raw)); err != nil {
		return 0, 0, "", errors.New("report image is truncated or invalid")
	}
	return cfg.Width, cfg.Height, format, nil
}

func wordEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

type docxDocument struct {
	body    strings.Builder
	images  []ReportImage
	formats []string
	err     error
}

// Write implements the destination used by xml.EscapeText. The check happens
// before every write, rather than after a large escaped string was allocated.
func (d *docxDocument) Write(p []byte) (int, error) {
	if d.err != nil {
		return 0, d.err
	}
	if len(p) > docxMaxBodyXML-d.body.Len() {
		d.err = errDOCXSize
		return 0, d.err
	}
	return d.body.Write(p)
}

func (d *docxDocument) writeXML(parts ...string) {
	if d.err != nil {
		return
	}
	n := 0
	for _, p := range parts {
		if len(p) > docxMaxBodyXML-d.body.Len()-n {
			d.err = errDOCXSize
			return
		}
		n += len(p)
	}
	for _, p := range parts {
		_, _ = d.body.WriteString(p)
	}
}

// forWordLines avoids strings.Split's per-line slice allocation. CRLF is one
// break, and a lone CR is a break too, matching Word paragraph normalization.
func forWordLines(text string, visit func(string) bool) {
	for {
		i := strings.IndexAny(text, "\r\n")
		if i < 0 {
			visit(text)
			return
		}
		if !visit(text[:i]) {
			return
		}
		n := i + 1
		if text[i] == '\r' && n < len(text) && text[n] == '\n' {
			n++
		}
		text = text[n:]
	}
}

func (d *docxDocument) paragraph(style, text string) {
	if d.err != nil {
		return
	}
	forWordLines(text, func(line string) bool {
		d.writeXML(`<w:p><w:pPr><w:pStyle w:val="`, style, `"/></w:pPr><w:r><w:t xml:space="preserve">`)
		if d.err != nil {
			return false
		}
		if err := xml.EscapeText(d, []byte(line)); err != nil {
			d.err = err
			return false
		}
		d.writeXML(`</w:t></w:r></w:p>`)
		return d.err == nil
	})
}

func (d *docxDocument) table(rows [][2]string) {
	d.writeXML(`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:insideH w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="2400"/><w:gridCol w:w="6600"/></w:tblGrid>`)
	for _, row := range rows {
		if d.err != nil {
			return
		}
		d.writeXML(`<w:tr>`)
		for _, cell := range row {
			d.writeXML(`<w:tc><w:tcPr><w:tcW w:w="4500" w:type="dxa"/></w:tcPr>`)
			d.paragraph("Normal", cell)
			d.writeXML(`</w:tc>`)
		}
		d.writeXML(`</w:tr>`)
	}
	d.writeXML(`</w:tbl>`)
}

func (d *docxDocument) picture(img ReportImage) error {
	if d.err != nil {
		return d.err
	}
	w, h, format, err := docxPictureInfo(img.Data)
	if err != nil {
		return err
	}
	n := len(d.images) + 1
	d.images = append(d.images, img)
	d.formats = append(d.formats, format)
	cx := int64(5200000)
	cy := cx * int64(h) / int64(w)
	if cy > 6200000 {
		cx = cx * 6200000 / cy
		cy = 6200000
	}
	d.writeXML(fmt.Sprintf(`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="%d" cy="%d"/><wp:docPr id="%d" name="Saved image %d"/><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic><pic:nvPicPr><pic:cNvPr id="%d" name="Saved image %d"/><pic:cNvPicPr/></pic:nvPicPr><pic:blipFill><a:blip r:embed="img%d"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="%d" cy="%d"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`, cx, cy, n, n, n, n, n, cx, cy))
	if img.Caption != "" {
		d.paragraph("Caption", img.Caption)
	}
	return d.err
}

// markdown displays the existing renderer's text without resolving Markdown
// images, links, raw HTML, embedded objects or fields supplied by the record.
func (d *docxDocument) markdown(s string) {
	if d.err != nil {
		return
	}
	codeFence := ""
	forWordLines(s, func(line string) bool {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			count := len(trimmed) - len(strings.TrimLeft(trimmed, "`"))
			if codeFence == "" {
				codeFence = trimmed[:count]
			} else if trimmed == codeFence {
				codeFence = ""
			} else {
				d.paragraph("Code", line)
			}
			return d.err == nil
		}
		if codeFence != "" {
			d.paragraph("Code", line)
		} else if strings.HasPrefix(line, "### ") {
			d.paragraph("Heading2", strings.TrimPrefix(line, "### "))
		} else if strings.HasPrefix(line, "## ") {
			d.paragraph("Heading1", strings.TrimPrefix(line, "## "))
		} else if strings.HasPrefix(line, "# ") {
			d.paragraph("Heading1", strings.TrimPrefix(line, "# "))
		} else {
			d.paragraph("Normal", line)
		}
		return d.err == nil
	})
}

type docxTextBudget struct {
	bytes int
	lines int
}

func (b *docxTextBudget) add(text string) error {
	if len(text) > docxMaxText-b.bytes || !validWordText(text) {
		return errDOCXSize
	}
	lines := 1 + strings.Count(text, "\n") + strings.Count(text, "\r") - strings.Count(text, "\r\n")
	if lines > docxMaxLines-b.lines {
		return errDOCXSize
	}
	b.bytes += len(text)
	b.lines += lines
	return nil
}

// WriteDOCX exports saved findings using the base report's Markdown semantics.
// Input selection and permission checks belong to the authenticated caller. It
// never changes records, contacts targets or retrieves Markdown-linked files.
// Validation finishes before output is written, except for io.Writer failures.
func WriteDOCX(w io.Writer, t Template, findings []DocxFinding, generatedAt time.Time) error {
	return writeDOCX(w, t, findings, generatedAt, "")
}
func writeDOCX(w io.Writer, t Template, findings []DocxFinding, generatedAt time.Time, caseHeader string) error {
	if w == nil {
		return errors.New("report writer is required")
	}
	if err := t.Validate(); err != nil {
		return err
	}
	if len(findings) > MaxDOCXFindings {
		return errors.New("a report may contain at most 100 saved records")
	}
	rows := make([]*db.DBFinding, 0, len(findings))
	seen := make(map[int64]bool, len(findings))
	imageCount, imageBytes, bindingCount := 0, 0, 0
	budget := docxTextBudget{}
	if err := budget.add(caseHeader); err != nil {
		return err
	}
	for _, item := range findings {
		if item.Finding == nil || item.Finding.ID <= 0 || seen[item.Finding.ID] {
			return errors.New("report records must have distinct positive IDs")
		}
		seen[item.Finding.ID] = true
		rows = append(rows, item.Finding)
		f := item.Finding
		for _, text := range []string{f.Name, f.VulnClass, f.Severity, f.Summary, f.Evidence, f.Report, f.Status, f.ReportState, f.VerificationStatus, f.VerificationNote, f.TaskDescription, f.Counterevidence, f.ConfidenceRationale} {
			if err := budget.add(text); err != nil {
				return err
			}
		}
		if f.Reproduction != nil {
			if err := f.Reproduction.Validate(); err != nil {
				return err
			}
			raw, _ := json.Marshal(f.Reproduction)
			if err := budget.add(string(raw)); err != nil {
				return err
			}
		}
		if len(f.TrafficBindings) > docxMaxBindings-bindingCount {
			return errDOCXSize
		}
		bindingCount += len(f.TrafficBindings)
		for _, binding := range f.TrafficBindings {
			for _, text := range []string{binding.Role, binding.Note, binding.Snapshot.Method, binding.Snapshot.URL} {
				if err := budget.add(text); err != nil {
					return err
				}
			}
		}
		for _, img := range item.Images {
			imageCount++
			imageBytes += len(img.Data)
			if imageCount > docxMaxImages || imageBytes > docxMaxImageBytes || len(img.Caption) > 2000 || !validWordText(img.Caption) {
				return errors.New("report images exceed their count, size or caption limits")
			}
			if err := budget.add(img.Caption); err != nil {
				return err
			}
		}
	}
	// Work from a fresh slice: the common renderer sorts its own copy and never
	// rewrites the caller's saved records or verification states.
	text := FindingsMarkdown(rows, generatedAt)
	renderBudget := docxTextBudget{}
	if err := renderBudget.add(text); err != nil {
		return err
	}
	d := &docxDocument{}
	if t.Logo != "" {
		raw, _ := base64.StdEncoding.DecodeString(t.Logo)
		if err := d.picture(ReportImage{Data: raw}); err != nil {
			return err
		}
	}
	label := func(key string) string { return docxLabel(t.Locale, key) }
	d.paragraph("Title", nz(t.Title, label("Saved security audit report")))
	d.paragraph("Subtitle", t.Project)
	d.table([][2]string{{label("Prepared by"), t.Company}, {label("Client"), t.Client}, {label("Personnel"), t.Personnel}, {label("Generated"), generatedAt.Format(time.RFC3339)}})
	d.paragraph("Normal", label("This document exports saved records. Exporting it performs no new tests and does not change their verification or evidence status. Saved text is not translated."))
	d.paragraph("Heading1", label("Contents"))
	d.writeXML(`<w:p><w:fldSimple w:instr='TOC \o "1-2" \h \z \u'><w:r><w:t>`, wordEscape(label("Update this table of contents in Word")), `</w:t></w:r></w:fldSimple></w:p>`)
	if caseHeader != "" {
		d.markdown(caseHeader)
	}
	d.markdown(text)
	for _, item := range findings {
		if len(item.Images) == 0 {
			continue
		}
		d.paragraph("Heading2", fmt.Sprintf(label("Saved images — record #%d"), item.Finding.ID))
		for _, img := range item.Images {
			if err := d.picture(img); err != nil {
				return err
			}
		}
	}
	if d.err != nil {
		return d.err
	}
	return d.writeZIP(w, t.Footer)
}

func (d *docxDocument) writeZIP(w io.Writer, footer string) error {
	if d.err != nil {
		return d.err
	}
	const relNS = "http://schemas.openxmlformats.org/package/2006/relationships"
	const officeRel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture"><w:body>` + d.body.String() + `<w:sectPr><w:footerReference w:type="default" r:id="footer"/><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1134" w:right="1134" w:bottom="1134" w:left="1134" w:header="567" w:footer="567"/></w:sectPr></w:body></w:document>`
	rels := `<Relationships xmlns="` + relNS + `"><Relationship Id="styles" Type="` + officeRel + `styles" Target="styles.xml"/><Relationship Id="settings" Type="` + officeRel + `settings" Target="settings.xml"/><Relationship Id="footer" Type="` + officeRel + `footer" Target="footer1.xml"/>`
	files := map[string][]byte{
		"word/document.xml": []byte(document),
		"word/styles.xml":   []byte(docxStyles),
		"word/settings.xml": []byte(`<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:updateFields w:val="true"/></w:settings>`),
		"_rels/.rels":       []byte(`<Relationships xmlns="` + relNS + `"><Relationship Id="document" Type="` + officeRel + `officeDocument" Target="word/document.xml"/></Relationships>`),
	}
	for i, img := range d.images {
		name := fmt.Sprintf("image%d.%s", i+1, d.formats[i])
		files["word/media/"+name] = img.Data
		rels += fmt.Sprintf(`<Relationship Id="img%d" Type="%simage" Target="media/%s"/>`, i+1, officeRel, name)
	}
	files["word/_rels/document.xml.rels"] = []byte(rels + `</Relationships>`)
	files["word/footer1.xml"] = []byte(`<w:ftr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:p><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>` + wordEscape(footer) + ` · </w:t></w:r><w:fldSimple w:instr="PAGE"/><w:r><w:t> / </w:t></w:r><w:fldSimple w:instr="NUMPAGES"/></w:p></w:ftr>`)
	files["[Content_Types].xml"] = []byte(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="png" ContentType="image/png"/><Default Extension="jpeg" ContentType="image/jpeg"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/><Override PartName="/word/settings.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml"/><Override PartName="/word/footer1.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footer+xml"/></Types>`)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	z := zip.NewWriter(w)
	for _, name := range names {
		f, err := z.Create(name)
		if err != nil {
			_ = z.Close()
			return err
		}
		if _, err = f.Write(files[name]); err != nil {
			_ = z.Close()
			return err
		}
	}
	return z.Close()
}

const docxStyles = `<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:eastAsia="Noto Sans CJK SC"/><w:sz w:val="22"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="120" w:line="280" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style><w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:rPr><w:b/><w:sz w:val="40"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Subtitle"><w:name w:val="Subtitle"/><w:rPr><w:sz w:val="28"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:pPr><w:keepNext/><w:outlineLvl w:val="0"/><w:spacing w:before="300" w:after="180"/></w:pPr><w:rPr><w:b/><w:sz w:val="30"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:pPr><w:keepNext/><w:outlineLvl w:val="1"/><w:spacing w:before="180" w:after="100"/></w:pPr><w:rPr><w:b/><w:sz w:val="24"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Code"><w:name w:val="Code"/><w:pPr><w:shd w:fill="F3F5F7"/><w:wordWrap/></w:pPr><w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:eastAsia="Noto Sans Mono CJK SC"/><w:sz w:val="18"/></w:rPr></w:style><w:style w:type="paragraph" w:styleId="Caption"><w:name w:val="Caption"/><w:rPr><w:color w:val="666666"/><w:sz w:val="18"/></w:rPr></w:style></w:styles>`
