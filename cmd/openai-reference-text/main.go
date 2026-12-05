// openai-reference-text previews one local reference document as plain text.
// It has no database, model, network, or external-program integration.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hexsen929/openai/references"
)

const extractionTimeout = 10 * time.Second

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run returns 2 for usage errors and 1 for an unreadable or invalid document or
// failed output. The complete extraction is validated before any text is written.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("openai-reference-text", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: openai-reference-text [--] FILE")
		fmt.Fprintln(stderr, "Preview a regular local TXT, Markdown, CSV, JSON, YAML, or DOCX file.")
		fmt.Fprintf(stderr, "Input limit: %d bytes; extracted text limit: %d bytes. PDF is unsupported.\n", references.MaxUpload, references.MaxText)
		fmt.Fprintln(stderr, "Writes plain text to stdout. Does not edit the input or execute document content.")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 || flags.Arg(0) == "-" {
		flags.Usage()
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), extractionTimeout)
	defer cancel()
	text, err := extractFile(ctx, flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "openai-reference-text: %v\n", err)
		return 1
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if _, err := io.WriteString(stdout, text); err != nil {
		fmt.Fprintf(stderr, "openai-reference-text: write output: %v\n", err)
		return 1
	}
	return 0
}

func extractFile(ctx context.Context, filename string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	before, err := os.Lstat(filename)
	if err != nil {
		return "", fmt.Errorf("inspect input: %w", err)
	}
	if !before.Mode().IsRegular() {
		return "", fmt.Errorf("input must be a regular file, not a directory, device, pipe, socket, or symbolic link")
	}
	if before.Size() > int64(references.MaxUpload) {
		return "", references.ErrQuota
	}
	f, err := openInput(filename)
	if err != nil {
		return "", fmt.Errorf("open input: %w", err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("inspect opened input: %w", err)
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return "", fmt.Errorf("input changed while opening")
	}
	if opened.Size() > int64(references.MaxUpload) {
		return "", references.ErrQuota
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(references.MaxUpload)+1))
	if err != nil {
		return "", fmt.Errorf("read input: %w", err)
	}
	if len(raw) > references.MaxUpload {
		return "", references.ErrQuota
	}
	after, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("inspect read input: %w", err)
	}
	current, err := os.Lstat(filename)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(opened, current) ||
		after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
		return "", fmt.Errorf("input changed while reading")
	}
	return references.Extract(ctx, filepath.Base(filename), raw)
}
