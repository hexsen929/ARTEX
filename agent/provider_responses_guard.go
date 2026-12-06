package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// The SDK accepts EOF without a Responses terminal event. Validate the wire
// stream while passing its bytes through unchanged, so partial output still
// commits the call and existing retry logic cannot replay an executed tool.
type responsesStreamTransport struct{ base http.RoundTripper }

func (t responsesStreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 || req.Header.Get("Accept") != "text/event-stream" {
		return resp, err
	}
	rawContentType := resp.Header.Get("Content-Type")
	contentType, _, parseErr := mime.ParseMediaType(rawContentType)
	if rawContentType != "" && (parseErr != nil || contentType != "text/event-stream") {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("openai-responses: streaming request returned an incompatible Content-Type (expected text/event-stream)")
	}
	resp.Body = &responsesStreamBody{inner: resp.Body}
	return resp, nil
}

const maxResponsesFrameBytes = 1 << 20

type responsesStreamBody struct {
	inner    io.ReadCloser
	line     []byte
	event    string
	data     []byte
	terminal bool
	failed   error
}

func (b *responsesStreamBody) Read(p []byte) (int, error) {
	if b.failed != nil {
		return 0, b.failed
	}
	n, err := b.inner.Read(p)
	for _, c := range p[:n] {
		if c == '\n' {
			b.consumeLine(bytes.TrimSuffix(b.line, []byte{'\r'}))
			b.line = b.line[:0]
		} else {
			b.line = append(b.line, c)
		}
		if len(b.line)+len(b.data) > maxResponsesFrameBytes {
			b.failed = fmt.Errorf("openai-responses: stream frame exceeds the validation limit")
			break
		}
	}
	if b.failed != nil {
		return n, b.failed
	}
	if err == io.EOF {
		if len(b.line) > 0 {
			b.consumeLine(bytes.TrimSuffix(b.line, []byte{'\r'}))
			b.line = nil
		}
		b.consumeFrame()
		if !b.terminal {
			b.failed = fmt.Errorf("openai-responses: stream ended before a terminal event: %w", io.ErrUnexpectedEOF)
			return n, b.failed
		}
	}
	return n, err
}

func (b *responsesStreamBody) Close() error { return b.inner.Close() }

func (b *responsesStreamBody) consumeLine(line []byte) {
	if len(line) == 0 {
		b.consumeFrame()
	} else if bytes.HasPrefix(line, []byte("event:")) {
		b.event = strings.TrimSpace(string(line[len("event:"):]))
	} else if bytes.HasPrefix(line, []byte("data:")) {
		b.data = append(b.data, bytes.TrimPrefix(line[len("data:"):], []byte{' '})...)
		b.data = append(b.data, '\n')
	}
}

func (b *responsesStreamBody) consumeFrame() {
	var frame struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(b.data, &frame) == nil {
		kind := b.event
		if kind == "" {
			kind = frame.Type
		}
		switch kind {
		case "response.completed", "response.incomplete", "response.failed", "error":
			b.terminal = true
		}
	}
	b.event = ""
	b.data = b.data[:0]
}
