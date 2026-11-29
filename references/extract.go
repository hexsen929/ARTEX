// Package references extracts bounded, untrusted reference text for human
// readers. It does not execute documents, resolve relationships, access the
// network, write uploads to disk, or inject content into agents.
package references

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxUpload = 8 << 20
	MaxText   = 256 << 10

	maxFilenameBytes    = 240
	maxArchiveEntries   = 512
	maxArchiveBytes     = 16 << 20
	maxDocumentXMLBytes = 4 << 20
	maxContentTypeBytes = 64 << 10
	maxXMLDepth         = 128
	maxXMLTokens        = 200000
	wordNamespace       = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	strictWordNamespace = "http://purl.oclc.org/ooxml/wordprocessingml/main"
	contentTypeNS       = "http://schemas.openxmlformats.org/package/2006/content-types"
	wordMainType        = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
)

var (
	ErrInput         = errors.New("invalid reference document")
	ErrQuota         = errors.New("reference document limit exceeded")
	ErrUnsupported   = errors.New("unsupported reference document format")
	ErrActiveContent = errors.New("active document content is not supported")
)

// ValidText checks the UTF-8 byte limit and rejects NUL, including for text
// formats which are preserved literally rather than parsed or evaluated.
func ValidText(text string, maximum int) bool {
	return maximum >= 0 && len(text) <= maximum && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// Extract returns plain text from TXT, Markdown, CSV, JSON, YAML or DOCX.
// JSON, CSV and YAML remain literal text; no tags, includes, links or templates
// are evaluated. filename must be one filename, never an upload path. PDF is
// deliberately unsupported so extraction never starts an external program.
// Error classification uses errors.Is with the exported sentinel errors.
func Extract(ctx context.Context, filename string, raw []byte) (string, error) {
	if ctx == nil || !validFilename(filename) {
		return "", ErrInput
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(raw) > MaxUpload {
		return "", ErrQuota
	}
	var text string
	switch strings.ToLower(path.Ext(filename)) {
	case ".md", ".markdown", ".txt", ".csv", ".json", ".yaml", ".yml":
		if len(raw) > MaxText {
			return "", ErrQuota
		}
		text = string(raw)
	case ".docx":
		var err error
		text, err = extractDOCX(ctx, raw)
		if err != nil {
			return "", err
		}
	case ".pdf":
		return "", fmt.Errorf("%w: PDF; convert to text or DOCX first", ErrUnsupported)
	default:
		return "", ErrUnsupported
	}
	if !ValidText(text, MaxText) || strings.TrimSpace(text) == "" {
		return "", ErrInput
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return text, nil
}

func validFilename(name string) bool {
	if name == "" || len(name) > maxFilenameBytes || !utf8.ValidString(name) ||
		strings.TrimSpace(name) != name || name == "." || name == ".." ||
		strings.ContainsAny(name, "/\\:") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func archiveName(name string) (string, bool) {
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) ||
		strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\:\x00") {
		return "", false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "." || trimmed == ".." || path.Clean(trimmed) != trimmed || strings.HasPrefix(trimmed, "../") {
		return "", false
	}
	return strings.ToLower(trimmed), true
}

func activePart(name string) bool {
	return path.Base(name) == "vbaproject.bin" ||
		path.Base(name) == "vbadata.xml" ||
		strings.Contains(name, "/activex/") ||
		strings.Contains(name, "/embeddings/") ||
		strings.HasPrefix(name, "customui/") ||
		strings.HasSuffix(name, ".docm") || strings.HasSuffix(name, ".dotm")
}

func extractDOCX(ctx context.Context, raw []byte) (string, error) {
	if err := boundedArchiveDirectory(raw); err != nil {
		return "", err
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", ErrInput
	}
	if len(z.File) > maxArchiveEntries {
		return "", ErrQuota
	}
	var document, contentTypes *zip.File
	seen := make(map[string]bool, len(z.File))
	var total uint64
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		name, ok := archiveName(f.Name)
		if !ok || seen[name] || f.Flags&1 != 0 || f.Mode()&os.ModeSymlink != 0 ||
			(!f.FileInfo().IsDir() && !f.Mode().IsRegular()) {
			return "", ErrInput
		}
		seen[name] = true
		if activePart(name) {
			return "", ErrActiveContent
		}
		if f.UncompressedSize64 > maxArchiveBytes-total {
			return "", ErrQuota
		}
		total += f.UncompressedSize64
		switch f.Name {
		case "word/document.xml":
			document = f
		case "[Content_Types].xml":
			contentTypes = f
		}
	}
	if document == nil || contentTypes == nil {
		return "", ErrInput
	}
	metadata, err := readArchivePart(ctx, contentTypes, maxContentTypeBytes)
	if err != nil {
		return "", err
	}
	if err = validateContentTypes(ctx, metadata); err != nil {
		return "", err
	}
	xmlBody, err := readArchivePart(ctx, document, maxDocumentXMLBytes)
	if err != nil {
		return "", err
	}
	return extractWordXML(ctx, xmlBody)
}

// Cap the central directory before archive/zip allocates its File slice. ZIP64
// and multi-disk packages are unnecessary under our small upload/entry limits
// and are deliberately unsupported. No compressed member is opened here.
func boundedArchiveDirectory(raw []byte) error {
	const endSize = 22
	if len(raw) < endSize {
		return ErrInput
	}
	for i := len(raw) - endSize; i >= 0 && i >= len(raw)-endSize-65535; i-- {
		if !bytes.Equal(raw[i:i+4], []byte{'P', 'K', 5, 6}) {
			continue
		}
		e := raw[i:]
		if i+endSize+int(binary.LittleEndian.Uint16(e[20:22])) != len(raw) {
			continue
		}
		if binary.LittleEndian.Uint16(e[4:6]) != 0 || binary.LittleEndian.Uint16(e[6:8]) != 0 {
			return ErrInput
		}
		count := binary.LittleEndian.Uint16(e[10:12])
		if count > maxArchiveEntries {
			return ErrQuota
		}
		if binary.LittleEndian.Uint16(e[8:10]) != count {
			return ErrInput
		}
		size := uint64(binary.LittleEndian.Uint32(e[12:16]))
		offset := uint64(binary.LittleEndian.Uint32(e[16:20]))
		if offset+size > uint64(i) {
			return ErrInput
		}
		dir := raw[int(offset):int(offset+size)]
		actual := 0
		for len(dir) > 0 {
			if len(dir) < 46 || !bytes.Equal(dir[:4], []byte{'P', 'K', 1, 2}) {
				return ErrInput
			}
			n := 46 + int(binary.LittleEndian.Uint16(dir[28:30])) +
				int(binary.LittleEndian.Uint16(dir[30:32])) + int(binary.LittleEndian.Uint16(dir[32:34]))
			if n > len(dir) {
				return ErrInput
			}
			actual++
			if actual > maxArchiveEntries {
				return ErrQuota
			}
			dir = dir[n:]
		}
		if actual != int(count) {
			return ErrInput
		}
		return nil
	}
	return ErrInput
}

// Only the two explicitly selected parts are decompressed. Relationships,
// images, links and attachments are never opened, extracted or followed.
func readArchivePart(ctx context.Context, f *zip.File, maximum int) ([]byte, error) {
	if f.UncompressedSize64 > uint64(maximum) {
		return nil, ErrQuota
	}
	reader, err := f.Open()
	if err != nil {
		return nil, ErrInput
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(&contextReader{ctx: ctx, r: reader}, int64(maximum)+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrInput
	}
	if len(raw) > maximum {
		return nil, ErrQuota
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, ErrInput
	}
	return raw, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func checkedToken(ctx context.Context, d *xml.Decoder, count *int) (xml.Token, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	*count = *count + 1
	if *count > maxXMLTokens {
		return nil, ErrQuota
	}
	token, err := d.Token()
	if err != nil {
		if err == io.EOF {
			return nil, io.EOF
		}
		return nil, ErrInput
	}
	switch t := token.(type) {
	case xml.Directive:
		return nil, ErrActiveContent
	case xml.ProcInst:
		if t.Target != "xml" {
			return nil, ErrActiveContent
		}
	}
	return token, nil
}

func validateContentTypes(ctx context.Context, raw []byte) error {
	d := xml.NewDecoder(bytes.NewReader(raw))
	depth, count := 0, 0
	rootSeen, rootDone, mainSeen := false, false, false
	for {
		token, err := checkedToken(ctx, d, &count)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 16 {
				return ErrQuota
			}
			if depth == 1 {
				if rootSeen || rootDone || t.Name.Space != contentTypeNS || t.Name.Local != "Types" {
					return ErrInput
				}
				rootSeen = true
			}
			var part, contentType string
			partSeen, contentTypeSeen := false, false
			for _, a := range t.Attr {
				switch a.Name.Local {
				case "PartName":
					if partSeen {
						return ErrInput
					}
					partSeen = true
					part = a.Value
				case "ContentType":
					if contentTypeSeen {
						return ErrInput
					}
					contentTypeSeen = true
					contentType = a.Value
				}
			}
			lower := strings.ToLower(contentType)
			for _, marker := range []string{"macroenabled", "vbaproject", "activex", "oleobject"} {
				if strings.Contains(lower, marker) {
					return ErrActiveContent
				}
			}
			if part == "/word/document.xml" {
				if mainSeen || depth != 2 || t.Name.Space != contentTypeNS || t.Name.Local != "Override" || contentType != wordMainType {
					return ErrInput
				}
				mainSeen = true
			}
		case xml.EndElement:
			depth--
			if depth == 0 {
				rootDone = true
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(t)) != "" {
				return ErrInput
			}
		}
	}
	if !rootSeen || !rootDone || !mainSeen || depth != 0 {
		return ErrInput
	}
	return nil
}

func extractWordXML(ctx context.Context, raw []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	depth, count, bodyDepth, textDepth := 0, 0, 0, 0
	rootSeen, rootDone, bodySeen := false, false, false
	var b strings.Builder
	write := func(text string) error {
		if len(text) > MaxText-b.Len() {
			return ErrQuota
		}
		b.WriteString(text)
		return nil
	}
	for {
		token, err := checkedToken(ctx, d, &count)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth > maxXMLDepth {
				return "", ErrQuota
			}
			word := t.Name.Space == wordNamespace || t.Name.Space == strictWordNamespace
			if depth == 1 {
				if rootSeen || rootDone || !word || t.Name.Local != "document" {
					return "", ErrInput
				}
				rootSeen = true
			}
			if word {
				switch t.Name.Local {
				case "altChunk", "object", "control", "fldSimple", "fldChar", "instrText":
					return "", ErrActiveContent
				case "body":
					if bodySeen || depth != 2 {
						return "", ErrInput
					}
					bodySeen, bodyDepth = true, depth
				case "t":
					if bodyDepth > 0 {
						if textDepth != 0 {
							return "", ErrInput
						}
						textDepth = depth
					}
				case "tab":
					if bodyDepth > 0 {
						if err := write("\t"); err != nil {
							return "", err
						}
					}
				case "br", "cr":
					if bodyDepth > 0 {
						if err := write("\n"); err != nil {
							return "", err
						}
					}
				}
			}
		case xml.EndElement:
			word := t.Name.Space == wordNamespace || t.Name.Space == strictWordNamespace
			if word && t.Name.Local == "t" && textDepth == depth {
				textDepth = 0
			}
			if word && t.Name.Local == "p" && bodyDepth > 0 {
				if err := write("\n"); err != nil {
					return "", err
				}
			}
			if word && t.Name.Local == "body" && bodyDepth == depth {
				bodyDepth = 0
			}
			depth--
			if depth == 0 {
				rootDone = true
			}
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(t)) != "" {
				return "", ErrInput
			}
			if textDepth > 0 {
				if err := write(string(t)); err != nil {
					return "", err
				}
			}
		}
	}
	if !rootSeen || !rootDone || !bodySeen || depth != 0 {
		return "", ErrInput
	}
	return b.String(), nil
}

// ValidFilename is shared by the opt-in document library's PDF host adapter.
func ValidFilename(name string) bool { return validFilename(name) }
