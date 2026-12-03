package session

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestHTTPFormOptionsKeepAuthenticationSeparateFromCommand(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			const password = "synthetic-secret & value"
			const payload = "fixture payload + & = 中文"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method {
					t.Errorf("method = %s, want %s", r.Method, method)
				}
				if r.URL.Query().Get("keep") != "fixture" {
					t.Error("connection query parameter was lost")
				}
				if err := r.ParseForm(); err != nil {
					t.Errorf("parse form: %v", err)
					http.Error(w, "bad fixture form", http.StatusBadRequest)
					return
				}
				fields := r.PostForm
				if method == http.MethodGet {
					fields = r.URL.Query()
					if len(fields["command"]) != 1 {
						t.Error("GET left duplicate command values in the URL")
					}
				}
				if fields.Get("pass") != password || fields.Get("command") != payload {
					t.Errorf("authentication or command was not preserved: %#v", fields)
				}
				if _, exists := fields[password]; exists {
					t.Error("two-field mode exposed the secret as a form key")
				}
				_, _ = io.WriteString(w, "fixture response")
			}))
			defer srv.Close()
			sh, err := NewHTTPShell(srv.URL+"?keep=fixture&command=stale", password, "phpcmd", HTTPOptions{
				Method: strings.ToLower(method), CommandParam: "command",
			})
			if err != nil {
				t.Fatal(err)
			}
			fields := url.Values{password: {payload}}
			got, _, err := sh.postH(context.Background(), fields, 0)
			if err != nil || got != "fixture response" {
				t.Fatalf("transport result = %q, %v", got, err)
			}
			if sh.password != password || fields.Get(password) != payload || len(fields) != 1 {
				t.Fatal("applying HTTP options changed the secret or caller's fields")
			}
		})
	}
}

func TestHTTPFormWithoutCommandOptionKeepsSingleFieldProtocol(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
			return
		}
		if len(r.PostForm) != 1 || r.PostForm.Get("fixture_field") != "fixture payload" {
			t.Errorf("single-field protocol changed: %#v", r.PostForm)
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	sh, err := NewHTTPShell(srv.URL, "fixture_field", "phpcmd")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := sh.postH(context.Background(), url.Values{"fixture_field": {"fixture payload"}}, 0); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreLegacyHTTPOptionsAndExportCanonicalSecret(t *testing.T) {
	var sec Secret
	if err := json.Unmarshal([]byte(`{"url":"https://fixture.invalid/shell","password":"fixture-secret","lang":"phpcmd","platform":"linux","method":"get","cmd_param":"command","encoding":"GBK","target_os":"WINDOWS"}`), &sec); err != nil {
		t.Fatal(err)
	}
	sh, err := RestoreHTTPShell(41, sec)
	if err != nil {
		t.Fatal(err)
	}
	want := HTTPOptions{Method: "GET", CommandParam: "command", Encoding: "gbk", TargetOS: "windows"}
	if sh.ID() != 41 || sh.password != "fixture-secret" || sh.httpOptions != want || sh.platform != "windows" {
		t.Fatalf("legacy restore lost connection options: id=%d options=%#v platform=%s", sh.ID(), sh.httpOptions, sh.platform)
	}
	raw, err := json.Marshal(sh.Secret())
	if err != nil {
		t.Fatal(err)
	}
	var exported map[string]json.RawMessage
	if err := json.Unmarshal(raw, &exported); err != nil {
		t.Fatal(err)
	}
	if exported["http_options"] == nil {
		t.Fatal("canonical secret did not contain nested HTTP options")
	}
	for _, legacy := range []string{"method", "cmd_param", "encoding", "target_os"} {
		if exported[legacy] != nil {
			t.Fatalf("canonical export retained stale top-level option %s", legacy)
		}
	}
	var restored Secret
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	again, err := RestoreHTTPShell(41, restored)
	if err != nil || again == nil || again.httpOptions != want || again.password != sh.password {
		t.Fatalf("canonical secret did not round-trip: %v", err)
	}
}

func TestNestedHTTPOptionsAreAuthoritativeOverLegacyFields(t *testing.T) {
	for _, nested := range []*HTTPOptions{{Method: "POST", CommandParam: "code", TargetOS: "linux"}, {}} {
		sec := Secret{
			URL: "https://fixture.invalid/shell", Password: "fixture-secret", Lang: "phpcmd",
			Method: "GET", CmdParam: "old-command", Encoding: "gbk", TargetOS: "windows", Options: nested,
		}
		sh, err := RestoreHTTPShell(42, sec)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sh.httpOptions, *nested) {
			t.Fatalf("nested object was combined with stale legacy fields: %#v", sh.httpOptions)
		}
	}
}

func TestHTTPOptionsRejectAmbiguousFieldsAndRawTransportOverrides(t *testing.T) {
	for _, opts := range []HTTPOptions{{CommandParam: "pass"}, {CommandParam: "bad\x00key"}, {CommandParam: "command\n"}, {Method: "PUT"}, {TargetOS: "other"}} {
		if err := opts.Validate(); err == nil {
			t.Fatalf("invalid options accepted: %#v", opts)
		}
	}
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x42}, 32))
	for _, opts := range []HTTPOptions{{Method: "GET"}, {CommandParam: "command"}} {
		if _, err := RestoreHTTPShell(43, Secret{URL: "https://fixture.invalid/shell", Lang: "phpenc", Key: key, Options: &opts}); err == nil {
			t.Fatalf("encrypted session accepted a form override: %#v", opts)
		}
		if _, err := NewHTTPShell("https://fixture.invalid/shell", "0123456789abcdef", "phpxor", opts); err == nil {
			t.Fatalf("XOR session accepted a form override: %#v", opts)
		}
	}
}

func TestRestoreEncryptedHTTPOptionsPreservesRawPostProtocol(t *testing.T) {
	for _, mode := range []string{"gcm", "cbc"} {
		t.Run(mode, func(t *testing.T) {
			key := bytes.Repeat([]byte{0x42}, 32)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "text/plain" || r.URL.RawQuery != "keep=fixture" {
					t.Errorf("encrypted request was changed to a form: %s %s %s", r.Method, r.Header.Get("Content-Type"), r.URL.RawQuery)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read fixture request: %v", err)
					return
				}
				blob, err := base64.StdEncoding.DecodeString(string(body))
				if err != nil {
					t.Errorf("request was not raw base64: %v", err)
					return
				}
				frame, err := encDecrypt(key, mode, blob)
				if err != nil {
					t.Errorf("request did not preserve %s: %v", mode, err)
					return
				}
				plain, err := encUnframe(frame)
				var req encRequest
				if err != nil || json.Unmarshal(plain, &req) != nil || req.Op != "exec" || req.Code != base64.StdEncoding.EncodeToString([]byte("fixture payload")) {
					t.Errorf("unexpected encrypted request: %s, %v", plain, err)
					return
				}
				resp, err := json.Marshal(encResponse{OK: true, Out: base64.StdEncoding.EncodeToString([]byte("fixture response")), Mode: mode})
				if err != nil {
					t.Errorf("marshal fixture response: %v", err)
					return
				}
				sealed, err := encCrypt(key, mode, encFrame(resp))
				if err != nil {
					t.Errorf("seal fixture response: %v", err)
					return
				}
				_, _ = io.WriteString(w, base64.StdEncoding.EncodeToString(sealed))
			}))
			defer srv.Close()
			sh, err := RestoreHTTPShell(43, Secret{
				URL: srv.URL + "?keep=fixture", Lang: "phpenc", Key: base64.StdEncoding.EncodeToString(key), EncMode: mode,
				Options: &HTTPOptions{Method: "post", TargetOS: "linux"},
			})
			if err != nil {
				t.Fatal(err)
			}
			out, _, err := sh.postH(context.Background(), url.Values{"cmd": {"fixture payload"}}, 0)
			if err != nil || out != "fixture response" || sh.enc.Mode() != mode {
				t.Fatalf("restored encrypted transport = %q, %v, mode %q", out, err, sh.enc.Mode())
			}
		})
	}
}
