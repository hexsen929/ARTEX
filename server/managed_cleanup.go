package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type cleanupItem struct {
	Key        string            `json:"key"`
	Label      string            `json:"label"`
	Hint       string            `json:"hint"`
	Count      int               `json:"count"`
	Bytes      int64             `json:"bytes"`
	Paths      []string          `json:"-"`
	Signatures map[string]string `json:"-"`
}

var cleanupID = regexp.MustCompile(`^(?:conv[-_]?|conversation[-_]?)?([0-9]+)(?:\.[A-Za-z0-9]+)?$`)

func (s *Server) registerCleanupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/maintenance/cleanup", s.operatorCleanupScan)
	mux.HandleFunc("POST /api/maintenance/cleanup", s.operatorCleanupRun)
}
func cleanupPathSafe(root, p string) bool {
	a, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	fi, err := os.Lstat(a)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	b, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(a, b)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	cur := a
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}
func cleanupSize(p string) (int64, error) { n, _, err := cleanupTreeSnapshot(p); return n, err }
func cleanupTreeSnapshot(p string) (int64, string, error) {
	var n int64
	h := sha256.New()
	err := filepath.WalkDir(p, func(child string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink present; skip")
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(p, child)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s:%d:%d:%d\n", rel, fi.Mode(), fi.Size(), fi.ModTime().UnixNano())
		if !d.IsDir() {
			if !fi.Mode().IsRegular() {
				return fmt.Errorf("non-regular file present")
			}
			n += fi.Size()
		}
		return nil
	})
	return n, hex.EncodeToString(h.Sum(nil)), err
}

// Read bounded batches so a long-lived installation can scan all managed
// records without loading the directory or rejecting it at an entry limit.
func cleanupReadDir(ctx context.Context, root string, visit func(fs.DirEntry) error) error {
	dir, err := os.Open(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := dir.ReadDir(256)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := visit(entry); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (s *Server) scanOperatorCleanup(ctx context.Context) ([]cleanupItem, string, error) {
	alive := map[string]bool{}
	rows, err := s.m.pg.QueryContext(ctx, `SELECT 'task:'||id::text FROM tasks UNION ALL SELECT 'conv:'||id::text FROM conversations`)
	if err != nil {
		return nil, "", err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, "", err
		}
		alive[id] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, "", err
	}
	var archiveJobs int
	if err := s.m.pg.QueryRowContext(ctx, `SELECT count(*) FROM task_archives WHERE state!='ready'`).Scan(&archiveJobs); err != nil {
		return nil, "", err
	}
	defs := []struct {
		key, label, sub, owner string
		stale                  bool
	}{{"orphan_sessions", "Orphan conversation directories", "sessions", "conv:", false},
		{"orphan_transcripts", "Orphan conversation transcripts", "transcripts", "conv:", false},
		{"orphan_task_dirs", "Orphan task directories", "tasks", "task:", false},
		{"orphan_task_spills", "Orphan task spills", "spill/tasks", "task:", false},
		{"orphan_session_spills", "Orphan conversation spills", "spill/sessions", "conv:", false},
		{"stale_staging", "Archive staging residues", "archives/tasks/.staging", "", true}}

	out := []cleanupItem{}
	h := sha256.New()
	for _, d := range defs {
		item := cleanupItem{Key: d.key, Label: d.label, Hint: "Only unowned managed records without symlinks or open files; staging must be older than 24 hours"}
		item.Signatures = map[string]string{}
		if d.key == "stale_staging" && archiveJobs > 0 {
			item.Hint = "Active or recoverable archive resources retain all staging files"
			out = append(out, item)
			continue
		}
		root := filepath.Join(s.m.dir, d.sub)
		e := cleanupReadDir(ctx, root, func(de fs.DirEntry) error {
			p := filepath.Join(root, de.Name())
			if !cleanupPathSafe(s.m.dir, p) {
				return nil
			}
			fi, e := de.Info()
			if e != nil {
				return e
			}
			if d.stale {
				if time.Since(fi.ModTime()) < 24*time.Hour {
					return nil
				}
			} else {
				m := cleanupID.FindStringSubmatch(de.Name())
				if m == nil || alive[d.owner+m[1]] {
					return nil
				}
			}
			n, signature, e := cleanupTreeSnapshot(p)
			if e != nil {
				return nil
			}
			item.Paths = append(item.Paths, p)
			item.Signatures[p] = signature
			item.Count++
			item.Bytes += n
			return nil
		})
		if e != nil {
			return nil, "", e
		}
		// ReadDir batches use filesystem order; hash candidates in stable order
		// so cleanup's mandatory rescan accepts an unchanged filesystem.
		sort.Strings(item.Paths)
		for _, p := range item.Paths {
			fmt.Fprintf(h, "%s:%s:%s\n", d.key, p, item.Signatures[p])
		}
		out = append(out, item)
	}
	return out, hex.EncodeToString(h.Sum(nil)), nil
}
func (s *Server) operatorCleanupScan(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	items, token, err := s.scanOperatorCleanup(r.Context())
	if err != nil {
		extensionError(w, err)
		return
	}
	n, b := 0, int64(0)
	for _, i := range items {
		n += i.Count
		b += i.Bytes
	}
	writeJSON(w, 200, map[string]any{"items": items, "scan_token": token, "total_count": n, "total_bytes": b, "data_dir": s.m.dir})
}
func (s *Server) operatorCleanupRun(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	var v struct {
		Keys      []string `json:"keys"`
		ScanToken string   `json:"scan_token"`
	}
	if !reportDecode(w, r, &v) {
		return
	}
	if len(v.Keys) == 0 {
		writeErr(w, 400, "select cleanup categories")
		return
	}
	s.concMu.Lock()
	defer s.concMu.Unlock()
	items, token, err := s.scanOperatorCleanup(r.Context())
	if err != nil {
		extensionError(w, err)
		return
	}
	if v.ScanToken == "" || v.ScanToken != token {
		writeErr(w, 409, "rescan before cleanup; filesystem changed")
		return
	}
	selected := map[string]bool{}
	for _, k := range v.Keys {
		selected[k] = true
	}
	paths := []string{}
	snapshots := map[string]string{}
	for _, i := range items {
		if selected[i.Key] {
			paths = append(paths, i.Paths...)
			for p, signature := range i.Signatures {
				snapshots[p] = signature
			}
			delete(selected, i.Key)
		}
	}
	if len(selected) > 0 {
		writeErr(w, 400, "unknown cleanup category")
		return
	}
	sort.Strings(paths)
	lsof, err := exec.LookPath("lsof")
	if err != nil {
		writeErr(w, 503, "lsof required to prove files are not in use")
		return
	}
	removed := 0
	// The ownership scan and deletion share lifecycle admission lock. Use an
	// OS-confined root so a replaced intermediate symlink cannot escape dataDir.
	confined, err := os.OpenRoot(s.m.dir)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer confined.Close()
	for _, p := range paths {
		if !cleanupPathSafe(s.m.dir, p) {
			writeErr(w, 409, "cleanup path changed")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		cmd := exec.CommandContext(ctx, lsof, "-t", "+D", p)
		if fi, e := os.Stat(p); e == nil && !fi.IsDir() {
			cmd = exec.CommandContext(ctx, lsof, "-t", p)
		}
		b, e := cmd.Output()
		deadline := ctx.Err()
		cancel()
		if deadline != nil {
			writeErr(w, 409, "open-file check timed out")
			return
		}
		if len(b) > 0 {
			writeErr(w, 409, "candidate still in use")
			return
		}
		if e != nil {
			if ex, ok := e.(*exec.ExitError); !ok || ex.ExitCode() != 1 {
				writeErr(w, 409, "open-file check unavailable")
				return
			}
		}
		if _, signature, e := cleanupTreeSnapshot(p); e != nil || signature != snapshots[p] {
			writeErr(w, 409, "candidate changed during cleanup checks; rescan")
			return
		}
		rel, e := filepath.Rel(s.m.dir, p)
		if e != nil {
			extensionError(w, e)
			return
		}
		if err = confined.RemoveAll(rel); err != nil {
			extensionError(w, err)
			return
		}
		removed++
	}
	writeJSON(w, 200, map[string]any{"removed": removed})
}
