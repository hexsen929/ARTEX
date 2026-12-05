package docrefs

import (
	"context"
	"errors"
	"path"
	"strings"

	"github.com/hexsen929/openai/references"
)

var ErrPDFUnavailable = errors.New("PDF extraction requires the configured Poppler converter")

type PDFConverter func(context.Context, []byte) (string, error)

// Non-PDF input uses the established inert parser. A PDF converter is injected
// by the host so it can retain the native executor identity and environment.
func Extract(ctx context.Context, name string, raw []byte, pdf PDFConverter) (string, error) {
	if ctx == nil || !references.ValidFilename(name) {
		return "", ErrInput
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(raw) > MaxUpload {
		return "", ErrQuota
	}
	if strings.ToLower(path.Ext(name)) != ".pdf" {
		text, err := references.Extract(ctx, name, raw)
		if errors.Is(err, references.ErrQuota) {
			return "", ErrQuota
		}
		if err != nil {
			return "", ErrInput
		}
		return text, nil
	}
	if pdf == nil {
		return "", ErrPDFUnavailable
	}
	text, err := pdf(ctx, raw)
	if err != nil {
		return "", err
	}
	if len(text) > MaxText {
		return "", ErrQuota
	}
	if !ValidText(text, MaxText) || strings.TrimSpace(text) == "" {
		return "", ErrInput
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return text, nil
}
