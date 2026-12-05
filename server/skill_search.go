package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hexsen929/openai/kb"
)

const operatorSkillMaxFileBytes = 256 << 10

// Deliberately bounded source/reference formats. Credential stores, hidden
// files, build outputs and binary artifacts never belong in skill search.
var operatorSkillTextExtensions = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".rst": true,
	".py": true, ".sh": true, ".bash": true, ".ps1": true, ".bat": true, ".cmd": true,
	".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true, ".jsx": true,
	".go": true, ".java": true, ".rb": true, ".pl": true, ".php": true, ".lua": true,
	".sql": true, ".yaml": true, ".yml": true, ".json": true, ".toml": true, ".ini": true,
	".cfg": true, ".conf": true, ".xml": true, ".html": true, ".htm": true, ".css": true,
	".http": true, ".nse": true, ".c": true, ".h": true, ".cpp": true, ".hpp": true,
	".rs": true, ".cs": true, ".swift": true, ".kt": true, ".m": true, ".mm": true,
	".jsp": true, ".asp": true, ".aspx": true, ".vue": true, ".svelte": true,
}

var operatorSkillCredential = regexp.MustCompile(`(?im)(?:-----BEGIN [A-Z ]*PRIVATE KEY-----|authorization["']?\s*:\s*["']?(?:bearer|basic)\s+[a-zA-Z0-9_+/.=-]{16,}|\b(?:sk-[a-zA-Z0-9_-]{20,}|gh[pousr]_[a-zA-Z0-9]{20,}|github_pat_[a-zA-Z0-9_]{20,})\b|["']?(?:api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|secret|token|password|passwd|authorization)["']?\s*[:=]\s*["']?[a-zA-Z0-9_+/.=-]{16,})`)

func operatorSkillIndexablePath(relative string) bool {
	parts := strings.Split(filepath.ToSlash(relative), "/")
	for _, part := range parts {
		name := strings.ToLower(part)
		if strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__" || name == "vendor" || name == "dist" || name == "build" {
			return false
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		for _, blocked := range []string{"secret", "secrets", "credential", "credentials", "token", "tokens", "id_rsa", "id_ed25519", "kubeconfig"} {
			if stem == blocked || strings.HasPrefix(stem, blocked+".") || strings.HasPrefix(stem, blocked+"-") || strings.HasPrefix(stem, blocked+"_") {
				return false
			}
		}
	}
	return operatorSkillTextExtensions[strings.ToLower(filepath.Ext(relative))]
}

func operatorSkillIndexableText(raw []byte) bool {
	return len(raw) <= operatorSkillMaxFileBytes && utf8.Valid(raw) && !bytes.ContainsRune(raw, 0) && !operatorSkillCredential.Match(raw)
}

// Called after a successful filesystem mutation (and once at startup). Keep
// filesystem success separate from an index failure: search retries a dirty
// index, so a transient DB failure cannot leave stale results permanently.
func (s *Server) refreshOperatorSkillIndex(ctx context.Context) {
	if s == nil || s.m == nil || s.m.pg == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if _, err := s.indexOperatorSkills(ctx); err != nil {
		slog.Warn("[skills] search index refresh failed", "err", err)
	}
}

type operatorSkillHit struct {
	Skill    string `json:"skill"`
	Path     string `json:"path"`
	Category string `json:"category"`
	Kind     string `json:"kind"`
	Snippet  string `json:"snippet"`
	Score    int    `json:"score"`
}

func (s *Server) registerSkillSearchRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/skills/search", s.operatorSkillSearch)
	mux.HandleFunc("POST /api/skills/reindex", s.operatorSkillReindex)
	mux.HandleFunc("PATCH /api/skills/{name}/category", s.operatorSkillCategory)
	mux.HandleFunc("PUT /api/skills/{name}/category", s.operatorSkillCategory)
	mux.HandleFunc("GET /api/operator/skill-categories", s.operatorSkillCategories)
}
func (s *Server) indexOperatorSkills(ctx context.Context) (int, error) {
	s.skillIndexMu.Lock()
	defer s.skillIndexMu.Unlock()
	s.skillIndexDirty.Store(true)
	n, err := s.rebuildOperatorSkillIndex(ctx)
	if err == nil {
		s.skillIndexDirty.Store(false)
	}
	return n, err
}

func (s *Server) rebuildOperatorSkillIndex(ctx context.Context) (int, error) {
	tx, err := s.m.pg.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7337741059)`); err != nil {
		return 0, err
	}
	stamp := time.Now()
	n, total := 0, 0
	err = filepath.WalkDir(s.skillDir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(s.skillDir, p)
		if err != nil {
			return err
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if len(parts) > 8 || d.Name() == "node_modules" || d.Name() == "__pycache__" || d.Name() == "vendor" || d.Name() == "dist" || d.Name() == "build" || strings.HasPrefix(d.Name(), ".") && rel != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !operatorSkillIndexablePath(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > operatorSkillMaxFileBytes {
			return nil
		}
		if n >= 4096 || int64(total)+info.Size() > 32<<20 {
			return fmt.Errorf("skill index exceeds bounded size")
		}
		// OpenRoot-style native resolution fences ancestor/symlink swaps.
		relative := filepath.ToSlash(rel)
		top := parts[0]
		if len(parts) < 2 || !validSkillName(top) {
			return nil
		}
		exists, cp, err := resolveSkillFile(s.skillDir, top, strings.TrimPrefix(relative, top+"/"))
		if err != nil || !exists {
			return fmt.Errorf("skill file changed during indexing")
		}
		_ = cp
		root, err := os.OpenRoot(s.skillDir)
		if err != nil {
			return err
		}
		f, err := root.Open(relative)
		root.Close()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(f, operatorSkillMaxFileBytes+1))
		f.Close()
		if err != nil || len(b) > operatorSkillMaxFileBytes {
			return fmt.Errorf("skill file exceeds index limit")
		}
		if !operatorSkillIndexableText(b) {
			return nil
		}
		name := parts[0]
		if len(parts) == 1 {
			name = strings.TrimSuffix(name, filepath.Ext(name))
		}
		if !validSkillName(name) {
			return nil
		}
		kind := "reference"
		if d.Name() == "SKILL.md" || len(parts) == 1 {
			kind = "skill"
		} else if !strings.EqualFold(filepath.Ext(p), ".md") && !strings.EqualFold(filepath.Ext(p), ".markdown") {
			kind = "source"
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO skill_docs(skill,path,kind,content,mtime,size,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(skill,path) DO UPDATE SET kind=EXCLUDED.kind,content=EXCLUDED.content,mtime=EXCLUDED.mtime,size=EXCLUDED.size,updated_at=EXCLUDED.updated_at`, name, filepath.ToSlash(rel), kind, string(b), info.ModTime().UnixNano(), len(b), stamp)
		if err != nil {
			return err
		}
		category := "other"
		for _, v := range []struct{ key, cat string }{{"web", "web"}, {"ad", "ad-internal"}, {"rev", "reverse"}, {"app", "reverse"}, {"pwn", "pwn"}, {"priv", "cloud-container"}, {"pivot", "webshell-c2"}, {"recon", "recon"}} {
			if strings.Contains(strings.ToLower(name), v.key) {
				category = v.cat
				break
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO skill_categories(skill,category,source) VALUES($1,$2,'inferred') ON CONFLICT(skill) DO NOTHING`, name, category)
		if err != nil {
			return err
		}
		n++
		total += len(b)
		return nil
	})
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM skill_docs WHERE updated_at<$1", stamp); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
func (s *Server) searchOperatorSkills(ctx context.Context, q string, limit int) ([]operatorSkillHit, error) {
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	terms := kb.Terms(q)
	hits := []operatorSkillHit{}
	if len(terms) == 0 {
		return hits, nil
	}
	rows, err := s.m.pg.QueryContext(ctx, `SELECT d.skill,d.path,d.kind,d.content,COALESCE(c.category,'other') FROM skill_docs d LEFT JOIN skill_categories c ON c.skill=d.skill ORDER BY d.skill,d.path LIMIT 4096`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h operatorSkillHit
		var content string
		if err = rows.Scan(&h.Skill, &h.Path, &h.Kind, &content, &h.Category); err != nil {
			return nil, err
		}
		low := strings.ToLower(content)
		pos := -1
		for _, t := range terms {
			if strings.Contains(strings.ToLower(h.Skill+" "+h.Path), t) {
				h.Score += 8
			}
			if i := strings.Index(low, t); i >= 0 {
				h.Score++
				if pos < 0 {
					pos = i
				}
			}
		}
		if h.Score == 0 {
			continue
		}
		rr := []rune(content)
		start := 0
		if pos > 0 {
			start = len([]rune(content[:pos])) - 100
			if start < 0 {
				start = 0
			}
		}
		end := start + 500
		if end > len(rr) {
			end = len(rr)
		}
		h.Snippet = string(rr[start:end])
		hits = append(hits, h)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}
func (s *Server) operatorSkillReindex(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	n, err := s.indexOperatorSkills(r.Context())
	if err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"indexed": n})
}
func (s *Server) operatorSkillSearch(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	q := r.URL.Query().Get("q")
	if len(q) > 2000 {
		writeErr(w, 400, "query too long")
		return
	}
	// Mutation hooks refresh once after writing. Typing a search does not walk
	// disk repeatedly; only a previously failed refresh needs to be retried.
	if s.skillIndexDirty.Load() {
		if _, err := s.indexOperatorSkills(r.Context()); err != nil {
			extensionError(w, err)
			return
		}
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	hits, err := s.searchOperatorSkills(r.Context(), q, n)
	if err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"q": q, "hits": hits})
}
func (s *Server) operatorSkillCategory(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	name := r.PathValue("name")
	var v struct {
		Category string `json:"category"`
	}
	if !reportDecode(w, r, &v) {
		return
	}
	if !validSkillName(name) || strings.TrimSpace(v.Category) == "" || len(v.Category) > 100 {
		writeErr(w, 400, "invalid skill/category")
		return
	}
	_, err := s.m.pg.ExecContext(r.Context(), `INSERT INTO skill_categories(skill,category,source) VALUES($1,$2,'manual') ON CONFLICT(skill) DO UPDATE SET category=EXCLUDED.category,source='manual',updated_at=now()`, name, v.Category)
	if err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
func (s *Server) operatorSkillCategories(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	rows, err := s.m.pg.QueryContext(r.Context(), "SELECT skill,category,source FROM skill_categories ORDER BY skill")
	if err != nil {
		extensionError(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var a, b, c string
		if err = rows.Scan(&a, &b, &c); err != nil {
			extensionError(w, err)
			return
		}
		out = append(out, map[string]string{"skill": a, "category": b, "source": c})
	}
	if err = rows.Err(); err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": out})
}
