package session

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type HTTPOptions struct {
	Method       string `json:"method,omitempty"`
	CommandParam string `json:"cmd_param,omitempty"`
	Encoding     string `json:"encoding,omitempty"`
	TargetOS     string `json:"target_os,omitempty"`
}

func (o HTTPOptions) normalized() HTTPOptions {
	o.Method = strings.ToUpper(strings.TrimSpace(o.Method))
	o.CommandParam = strings.TrimSpace(o.CommandParam)
	o.Encoding = strings.ToLower(strings.TrimSpace(o.Encoding))
	o.TargetOS = strings.ToLower(strings.TrimSpace(o.TargetOS))
	return o
}

func (o HTTPOptions) Validate() error {
	if strings.ContainsAny(o.CommandParam, "\x00\r\n") {
		return fmt.Errorf("invalid command parameter")
	}
	o = o.normalized()
	m := o.Method
	if m != "" && m != "GET" && m != "POST" {
		return fmt.Errorf("method must be GET or POST")
	}
	switch o.Encoding {
	case "", "auto", "utf-8", "utf8", "gbk", "gb18030":
	default:
		return fmt.Errorf("unsupported response encoding")
	}
	if len(o.CommandParam) > 200 {
		return fmt.Errorf("invalid command parameter")
	}
	if o.CommandParam == "pass" {
		return fmt.Errorf("command parameter must differ from the authentication field pass")
	}
	if o.TargetOS != "" && o.TargetOS != "linux" && o.TargetOS != "windows" {
		return fmt.Errorf("target_os must be linux or windows")
	}
	return nil
}
func (s *HTTPShell) applyHTTPOptions(o HTTPOptions) error {
	if err := o.Validate(); err != nil {
		return err
	}
	o = o.normalized()
	if (s.transport == "xor" || s.enc != nil) && ((o.Method != "" && o.Method != "POST") || o.CommandParam != "") {
		return fmt.Errorf("encrypted and phpxor sessions use raw POST; method and command parameter overrides are not supported")
	}
	s.httpOptions = o
	if o.TargetOS != "" {
		s.SetPlatform(o.TargetOS)
	}
	return nil
}
func decodeShellBody(b []byte, encoding string) (string, error) {
	switch strings.ToLower(encoding) {
	case "gbk", "gb18030":
		v, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
		return string(v), err
	case "auto":
		if !utf8.Valid(b) {
			v, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
			return string(v), err
		}
	}
	return string(b), nil
}
func (s *HTTPShell) Eval(ctx context.Context, code string, timeout time.Duration) (string, error) {
	if s.lang != "php" || s.enc != nil {
		return "", fmt.Errorf("raw eval requires a plaintext PHP eval session")
	}
	if len(code) > 128<<10 {
		return "", fmt.Errorf("code too large")
	}
	s.execMu.Lock()
	defer s.execMu.Unlock()
	m := newSentinel()
	return s.phpFileOp(ctx, "echo '"+m.start+"';"+code+";echo '"+m.end+"';", m, timeout)
}
