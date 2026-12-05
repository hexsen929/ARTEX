package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/kb"
)

func (s *Server) registerKBTransferRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/kb/export", s.kbExport)
	mux.HandleFunc("POST /api/kb/restore", s.kbRestore)
	mux.HandleFunc("GET /api/kb/backups", s.kbBackups)
	mux.HandleFunc("POST /api/kb/backups", s.kbBackupCreate)
	mux.HandleFunc("GET /api/kb/backups/{name}", s.kbBackupFile)
	mux.HandleFunc("DELETE /api/kb/backups/{name}", s.kbBackupFile)
	mux.HandleFunc("GET /api/kb/share-tokens", s.kbShareTokens)
	mux.HandleFunc("POST /api/kb/share-tokens", s.kbShareTokens)
	mux.HandleFunc("POST /api/kb/share-tokens/{id}/revoke", s.kbShareRevoke)
	mux.HandleFunc("DELETE /api/kb/share-tokens/{id}", s.kbShareRevoke)
	mux.HandleFunc("POST /api/kb/sync", s.kbSync)
}

func (s *Server) kbRestore(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	report, err := decodeKBTransfer(r.Context(), s.m.pg, http.MaxBytesReader(w, r.Body, 512<<20), r.URL.Query().Get("dry_run") == "1")
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": "Incomplete knowledge restore; committed batches are listed in report and retry skips existing entries", "report": report})
		return
	}
	writeJSON(w, 200, report)
}
func (s *Server) kbExport(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="openai-knowledge.json"`)
	// Complete the export before sending HTTP 200: errors cannot produce a
	// superficially successful, truncated JSON download.
	f, err := os.CreateTemp("", "openai-kb-export-*.json")
	if err != nil {
		pocError(w, err)
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = s.m.pg.KBExportShareTo(r.Context(), f, r.URL.Query().Get("content") != "0"); err != nil {
		pocError(w, err)
		return
	}
	st, err := f.Stat()
	if err != nil {
		pocError(w, err)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(st.Size()))
	_, _ = f.Seek(0, 0)
	_, _ = io.Copy(w, f)
}

var kbBackupName = regexp.MustCompile(`^kb-[0-9]{8}T[0-9]{9}-[a-zA-Z0-9]+\.json$`)
var kbBackupMu sync.Mutex

func (s *Server) kbBackupDir() (string, error) {
	dir := filepath.Join(s.dataDir, "kb-backups")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("invalid backup directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}
func (s *Server) kbBackups(w http.ResponseWriter, r *http.Request) {
	dir, err := s.kbBackupDir()
	if err != nil {
		pocError(w, err)
		return
	}
	fs, err := os.ReadDir(dir)
	if err != nil {
		pocError(w, err)
		return
	}
	type backup struct {
		Name     string    `json:"name"`
		Size     int64     `json:"size"`
		Modified time.Time `json:"modified"`
	}
	out := []backup{}
	for _, f := range fs {
		if !kbBackupName.MatchString(f.Name()) || f.Type()&os.ModeSymlink != 0 {
			continue
		}
		st, err := f.Info()
		if err == nil && st.Mode().IsRegular() {
			out = append(out, backup{f.Name(), st.Size(), st.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	writeJSON(w, 200, map[string]any{"items": out})
}
func (s *Server) kbBackupCreate(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	kbBackupMu.Lock()
	defer kbBackupMu.Unlock()
	dir, err := s.kbBackupDir()
	if err != nil {
		pocError(w, err)
		return
	}
	fs, err := os.ReadDir(dir)
	if err != nil {
		pocError(w, err)
		return
	}
	count := 0
	for _, f := range fs {
		if kbBackupName.MatchString(f.Name()) {
			count++
		}
	}
	if count >= 32 {
		writeErr(w, 409, "Delete an old knowledge backup first (maximum 32)")
		return
	}
	f, err := os.CreateTemp(dir, ".partial-")
	if err != nil {
		pocError(w, err)
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = s.m.pg.KBExportTo(r.Context(), f, true); err != nil {
		pocError(w, err)
		return
	}
	if err = f.Sync(); err != nil {
		pocError(w, err)
		return
	}
	if err = f.Close(); err != nil {
		pocError(w, err)
		return
	}
	name := "kb-" + time.Now().UTC().Format("20060102T150405000") + "-" + strings.TrimPrefix(filepath.Base(f.Name()), ".partial-") + ".json"
	if err = os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{"name": name})
}
func (s *Server) kbBackupFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !kbBackupName.MatchString(name) {
		writeErr(w, 400, "Invalid backup name")
		return
	}
	dir, err := s.kbBackupDir()
	if err != nil {
		pocError(w, err)
		return
	}
	p := filepath.Join(dir, name)
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		writeErr(w, 404, "Backup not found")
		return
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		pocError(w, err)
		return
	}
	defer root.Close()
	if r.Method == http.MethodDelete {
		if err = root.Remove(name); err != nil {
			pocError(w, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"deleted": true})
		return
	}
	f, err := root.Open(name)
	if err != nil {
		writeErr(w, 404, "Backup not found")
		return
	}
	defer f.Close()
	st, err = f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		writeErr(w, 404, "Backup not found")
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	http.ServeContent(w, r, name, st.ModTime(), f)
}
func (s *Server) kbShareTokens(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	if r.Method == http.MethodGet {
		items, err := s.m.pg.KBListShares(r.Context())
		if err != nil {
			pocError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	var v struct {
		Name string `json:"name"`
		TTL  int    `json:"ttl_minutes"`
	}
	if !pocDecode(w, r, &v) {
		return
	}
	if v.TTL == 0 {
		v.TTL = 60
	}
	if v.TTL < 1 || v.TTL > 1440 || strings.TrimSpace(v.Name) == "" || len(v.Name) > 120 {
		writeErr(w, 400, "name and TTL of 1–1440 minutes required")
		return
	}
	item, token, err := s.m.pg.KBCreateShare(r.Context(), v.Name, time.Duration(v.TTL)*time.Minute)
	if err != nil {
		if errors.Is(err, db.ErrKBShareLimit) {
			writeErr(w, 409, err.Error())
			return
		}
		pocError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, map[string]any{"item": item, "token": token, "scope": "GET /api/kb/export only; X-OpenAI-KB-Token header"})
}
func (s *Server) kbShareRevoke(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	if err := s.m.pg.KBRevokeShare(r.Context(), r.PathValue("id"), r.Method == http.MethodDelete); err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// A sharing token is accepted for exactly one read-only route. It is never a
// general API session and is not accepted through query strings or cookies.
func (s *Server) kbShareAuthorized(r *http.Request) bool {
	return r.Method == http.MethodGet && r.URL.Path == "/api/kb/export" && s.m != nil && s.m.pg != nil && s.m.pg.KBShareValid(r.Context(), r.Header.Get("X-OpenAI-KB-Token"))
}

// Remote sync disables environment proxies and redirects, requires HTTPS,
// limits body/time, and never persists the token.
func kbRemoteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("remote export URL required without credentials/query/fragment")
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("remote export requires HTTPS")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, "/api/kb/export") {
		u.Path += "/api/kb/export"
	}
	u.RawPath = ""
	return u, nil
}
func decodeKBTransfer(ctx context.Context, pg *db.DB, r io.Reader, dry bool) (db.KBImportReport, error) {
	return decodeKBTransferWithImporter(r, dry, func(entries []kb.Entry) (db.KBImportReport, error) {
		return pg.KBImportBatch(ctx, entries, dry)
	})
}

func decodeKBTransferWithImporter(r io.Reader, dry bool, importBatch func([]kb.Entry) (db.KBImportReport, error)) (db.KBImportReport, error) {
	out := db.KBImportReport{DryRun: dry, Errors: []db.KBImportIssue{}}
	d := json.NewDecoder(bufio.NewReader(r))
	token, err := d.Token()
	if err != nil {
		return out, err
	}
	total := 0
	seen := map[string]bool{}
	readEntries := func() error {
		batch := []kb.Entry{}
		indices := []int{}
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			report, err := importBatch(batch)
			out.Imported += report.Imported
			out.Existing += report.Existing
			out.Invalid += report.Invalid
			out.MissingContent += report.MissingContent
			for _, v := range report.Errors {
				if v.Index >= 0 && v.Index < len(indices) {
					v.Index = indices[v.Index]
				}
				if len(out.Errors) < 100 {
					out.Errors = append(out.Errors, v)
				}
			}
			batch = nil
			indices = nil
			return err
		}
		for d.More() {
			var raw json.RawMessage
			if err := d.Decode(&raw); err != nil {
				return err
			}
			total++
			if total > 100000 {
				return fmt.Errorf("transfer exceeds 100000 entries")
			}
			var e kb.Entry
			if err := json.Unmarshal(raw, &e); err != nil || len(raw) == 0 || raw[0] != '{' {
				out.Invalid++
				if len(out.Errors) < 100 {
					out.Errors = append(out.Errors, db.KBImportIssue{Index: total - 1, Error: "entry must be a valid knowledge object"})
				}
				continue
			}
			// Preview and import count duplicate codes consistently even across
			// database batches and for both accepted envelope shapes.
			if e.Validate() == nil {
				if seen[e.Code] {
					out.Existing++
					if strings.TrimSpace(e.Content) == "" {
						out.MissingContent++
					}
					continue
				}
				seen[e.Code] = true
			}
			batch = append(batch, e)
			indices = append(indices, total-1)
			if len(batch) == 200 {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		if err := flush(); err != nil {
			return err
		}
		if end, err := d.Token(); err != nil || end != json.Delim(']') {
			return fmt.Errorf("incomplete knowledge entries array")
		}
		return nil
	}
	switch token {
	case json.Delim('['):
		err = readEntries()
	case json.Delim('{'):
		found := false
		for d.More() {
			key, tokenErr := d.Token()
			if tokenErr != nil {
				return out, tokenErr
			}
			if key != "entries" {
				var ignored json.RawMessage
				if err = d.Decode(&ignored); err != nil {
					return out, err
				}
				continue
			}
			if found {
				return out, fmt.Errorf("duplicate entries field")
			}
			found = true
			if start, tokenErr := d.Token(); tokenErr != nil || start != json.Delim('[') {
				return out, fmt.Errorf("entries array required")
			}
			if err = readEntries(); err != nil {
				return out, err
			}
		}
		if end, tokenErr := d.Token(); tokenErr != nil || end != json.Delim('}') {
			return out, fmt.Errorf("incomplete knowledge export object")
		}
		if !found {
			return out, fmt.Errorf("missing entries")
		}
	default:
		return out, fmt.Errorf("knowledge entries array or export object required")
	}
	if err != nil {
		return out, err
	}
	if d.Decode(new(any)) != io.EOF {
		return out, fmt.Errorf("trailing or oversized transfer data")
	}
	return out, nil
}

func kbPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	blocked := []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("100::/64"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
	}
	for _, prefix := range blocked {
		if prefix.Contains(a) {
			return false
		}
	}
	if a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	return true
}
func kbPublicTransport() *http.Transport {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, entry := range ips {
			if !kbPublicIP(entry.IP) {
				continue
			}
			conn, err := d.DialContext(ctx, network, net.JoinHostPort(entry.IP.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, fmt.Errorf("remote host has no permitted public address")
	}, ResponseHeaderTimeout: 20 * time.Second}
}

func (s *Server) kbSync(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	var v struct {
		URL    string `json:"url"`
		Token  string `json:"token"`
		DryRun bool   `json:"dry_run"`
	}
	if !pocDecode(w, r, &v) {
		return
	}
	if len(v.Token) != 46 || !strings.HasPrefix(v.Token, "kb_") {
		writeErr(w, 400, "valid read-only export token required")
		return
	}
	for _, c := range v.Token[3:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			writeErr(w, 400, "invalid export token")
			return
		}
	}
	u, err := kbRemoteURL(v.URL)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		writeErr(w, 400, "Invalid export URL")
		return
	}
	req.Header.Set("X-OpenAI-KB-Token", v.Token)
	client := &http.Client{Transport: kbPublicTransport(), CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("redirects refused") }}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, 502, "Remote knowledge connection failed")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		writeErr(w, 502, "Remote knowledge export refused")
		return
	}
	if resp.ContentLength > 512<<20 {
		writeErr(w, 413, "Remote export exceeds 512 MiB")
		return
	}
	report, err := decodeKBTransfer(ctx, s.m.pg, io.LimitReader(resp.Body, (512<<20)+1), v.DryRun)
	if err != nil {
		writeJSON(w, 422, map[string]any{"error": "Incomplete remote transfer; committed batches are listed in report and retry skips existing entries", "report": report})
		return
	}
	writeJSON(w, 200, report)
}
