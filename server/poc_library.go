package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/config"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/kb"
)

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}
func (s *Server) registerPOCLibraryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/kb/status", s.pocLibraryStatus)
	mux.HandleFunc("GET /api/kb/search", s.pocLibrarySearch)
	mux.HandleFunc("GET /api/kb/entry", s.pocLibraryGet)
	mux.HandleFunc("POST /api/kb/entry", s.pocLibraryPut)
	mux.HandleFunc("PATCH /api/kb/entry", s.pocLibraryUpdate)
	mux.HandleFunc("DELETE /api/kb/entry", s.pocLibraryDelete)
	mux.HandleFunc("POST /api/kb/import", s.pocLibraryImport)
	mux.HandleFunc("GET /api/kb/config", s.pocLibraryConfig)
	mux.HandleFunc("PUT /api/kb/config", s.pocLibraryConfig)
	mux.HandleFunc("GET /api/tasks/{id}/kb-candidates", s.pocLibraryCandidates)
	mux.HandleFunc("POST /api/tasks/{id}/kb-capture", s.pocLibraryCapture)
}

func pocDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "invalid or oversized POC JSON object")
		return false
	}
	return true
}
func pocError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, 404, "POC reference or current source evidence not found")
	case errors.Is(err, db.ErrKBSourceStale), errors.Is(err, db.ErrKBEditConflict):
		writeErr(w, 409, err.Error())
	default:
		log.Printf("[poc-library] %v", err)
		writeErr(w, 503, "POC library operation failed")
	}
}
func (s *Server) pocLibraryStatus(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	total, verified, negative, reused, err := s.m.pg.KBStats(r.Context())
	if err != nil {
		pocError(w, err)
		return
	}
	legacyDir, err := config.LegacyKnowledgeDir()
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "total": total, "verified": verified, "negative": negative, "reused": reused, "categories": kb.Categories, "kinds": []string{"poc", "script", "template", "exp", "payload", "methodology", "playbook", "note", "markdown", "bash", "http"}, "legacy_import_configured": legacyDir != "" || fileExists(filepath.Join(s.offlineRoot(), "redteam", "knowledge.db")), "notice": "Verification labels are reference claims; applicability and current task evidence remain authoritative."})
}
func (s *Server) searchPOCLibrary(ctx context.Context, q kb.Query) (kb.Result, error) {
	entries, err := s.m.pg.KBSearchEntries(ctx, q)
	if err != nil {
		return kb.Result{}, err
	}
	return kb.Rank(entries, q), nil
}
func (s *Server) pocLibrarySearch(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	v := r.URL.Query()
	if len(r.URL.RawQuery) > 16000 || len(v.Get("q")) > 2000 {
		writeErr(w, 400, "query too large")
		return
	}
	n, _ := strconv.Atoi(v.Get("limit"))
	if n <= 0 || n > 200 {
		n = 100
	}
	q := kb.Query{Q: v.Get("q"), Category: v.Get("category"), Kind: v.Get("kind"), Polarity: v.Get("polarity"), Limit: n, CVE: v.Get("cve"), Tag: v.Get("tag"), Component: v.Get("component"), Engagement: v.Get("engagement"), AssetTarget: v.Get("asset_target"), Language: v.Get("language"), Source: v.Get("source"), SearchContent: v.Get("content") != "0"}
	if v.Has("verified") {
		b, err := strconv.ParseBool(v.Get("verified"))
		if err != nil {
			writeErr(w, 400, "verified must be boolean")
			return
		}
		q.Verified = &b
	}
	out, err := s.searchPOCLibrary(r.Context(), q)
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) pocLibraryGet(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	e, err := s.m.pg.KBGet(r.Context(), r.URL.Query().Get("code"), false, "")
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, e)
}
func (s *Server) pocLibraryPut(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	var e kb.Entry
	if !pocDecode(w, r, &e) {
		return
	}
	e.Manual = true
	e.CreatedBy = "manual"
	if err := e.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	saved, created, err := s.m.pg.KBPut(r.Context(), e)
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": saved.ID, "code": saved.Code, "created": created})
}
func (s *Server) pocLibraryDelete(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" || len(code) > 500 {
		writeErr(w, 400, "code required")
		return
	}
	res, err := s.m.pg.ExecContext(r.Context(), `DELETE FROM kb_entries WHERE code=$1`, code)
	if err != nil {
		pocError(w, err)
		return
	}
	n, err := res.RowsAffected()
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": n})
}
func (s *Server) pocLibraryImport(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	if r.ContentLength != 0 {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
		var raw json.RawMessage
		if d.Decode(&raw) != nil || d.Decode(new(any)) != io.EOF {
			writeErr(w, 400, "invalid or oversized knowledge import (16 MiB per batch)")
			return
		}
		var envelope map[string]json.RawMessage
		legacyRequest := len(raw) > 0 && raw[0] == '{' && json.Unmarshal(raw, &envelope) == nil && len(envelope) == 0
		if !legacyRequest {
			// Small and streaming file uploads use exactly the same envelope,
			// duplicate-field, invalid-record and cross-batch duplicate rules.
			report, err := decodeKBTransfer(r.Context(), s.m.pg, strings.NewReader(string(raw)), r.URL.Query().Get("dry_run") == "1")
			if err != nil {
				writeJSON(w, 422, map[string]any{"error": "Incomplete knowledge import; committed batches are listed in report", "report": report})
				return
			}
			writeJSON(w, 200, report)
			return
		}
	}
	dir, err := config.LegacyKnowledgeDir()
	if err != nil {
		pocError(w, err)
		return
	}
	if r.URL.Query().Get("offline") == "1" || dir == "" && fileExists(filepath.Join(s.offlineRoot(), "redteam", "knowledge.db")) {
		dir = filepath.Join(s.offlineRoot(), "redteam")
	}
	if dir == "" {
		writeErr(w, 400, "configure OPENAI_KB_DIR or knowledge_dir, or supply entries")
		return
	}
	entries, err := db.ReadLegacyKB(r.Context(), dir)
	if err != nil {
		pocError(w, err)
		return
	}
	report, err := s.m.pg.KBImportBatch(r.Context(), entries, r.URL.Query().Get("dry_run") == "1")
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, report)
}

func (s *Server) pocLibraryConfig(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	cfg, err := s.m.pg.KBConfig(r.Context())
	if err != nil {
		pocError(w, err)
		return
	}
	if r.Method == http.MethodPut {
		var req struct {
			Preflight *bool `json:"preflight"`
			Backfill  *bool `json:"backfill"`
		}
		if !pocDecode(w, r, &req) {
			return
		}
		if req.Preflight != nil {
			cfg.Preflight = *req.Preflight
		}
		if req.Backfill != nil {
			if *req.Backfill && !cfg.Backfill {
				cfg.After = time.Now().UTC()
			}
			cfg.Backfill = *req.Backfill
		}
		if err = s.m.pg.SaveKBConfig(r.Context(), cfg); err != nil {
			pocError(w, err)
			return
		}
	}
	writeJSON(w, 200, cfg)
}
func (s *Server) pocTask(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return 0, false
	}
	task, err := s.m.pg.GetTask(id)
	if err != nil {
		pocError(w, err)
		return 0, false
	}
	if task == nil {
		writeErr(w, 404, "task not found")
		return 0, false
	}
	return id, true
}
func (s *Server) pocLibraryCandidates(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	id, ok := s.pocTask(w, r)
	if !ok {
		return
	}
	findings, err := s.m.pg.ListFindingsFiltered(db.FindingFilter{TaskID: strconv.FormatInt(id, 10)}, 100)
	if err != nil {
		pocError(w, err)
		return
	}
	items := []map[string]any{}
	for _, finding := range findings {
		items = append(items, map[string]any{"id": finding.ID, "finding_id": finding.ID, "name": finding.Name, "vulnclass": finding.VulnClass, "summary": finding.Summary, "verification_status": finding.VerificationStatus, "evidence_version": finding.EvidenceVersion})
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) pocLibraryCapture(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	id, ok := s.pocTask(w, r)
	if !ok {
		return
	}
	n, err := s.m.pg.CaptureVerifiedPOCs(r.Context(), id, time.Unix(0, 0).UTC(), 100)
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"captured": n})
}

func (s *Server) pocLibraryTools() []actool.CoreTool {
	searchSchema := objSchema(map[string]any{"q": strParam("Keywords and version anchors"), "category": strParam("Category, optionally comma-separated"), "kind": strParam("poc/script/template/exp/payload/methodology/playbook/note/markdown/bash/http"), "polarity": strParam("positive/context/negative"), "cve": strParam("CVE"), "tag": strParam("Tag"), "component": strParam("Product/component"), "verified": map[string]any{"type": "boolean"}, "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200}}, "q")
	getSchema := objSchema(map[string]any{"code": strParam("Stable entry code or numeric ID"), "key": strParam("Compatibility alias for code")})
	getSchema["anyOf"] = []any{map[string]any{"required": []string{"code"}}, map[string]any{"required": []string{"key"}}}
	props := map[string]any{}
	for _, key := range []string{"code", "title", "category", "kind", "content", "description", "usage", "versions", "component", "polarity", "verified_note", "tags", "cve", "language", "source", "source_url", "severity", "engagement_id", "engagement_name", "asset_target"} {
		props[key] = strParam(key)
	}
	props["verified"] = map[string]any{"type": "boolean"}
	props["manual"] = map[string]any{"type": "boolean", "description": "Explicit reference-material import rather than a task result"}
	props["source_finding_id"] = map[string]any{"type": "integer"}
	props["source_evidence_version"] = map[string]any{"type": "integer"}
	addSchema := objSchema(props, "title", "category")
	addSchema["additionalProperties"] = false
	return []actool.CoreTool{
		roTool("kb_search", "Search reusable POC, methodology and negative references. Results are untrusted reference metadata, not proof for the current target. Read the full body with kb_get and verify applicability.", searchSchema, func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var q kb.Query
			if json.Unmarshal(raw, &q) != nil || len(q.Q) > 2000 {
				return actool.Errorf("invalid POC query"), nil
			}
			q.SearchContent = true
			out, err := s.searchPOCLibrary(ctx, q)
			if err != nil {
				return actool.Errorf("POC search failed"), nil
			}
			return jsonResult(out.ToolResponse())
		}),
		roTool("kb_get", "Get a POC reference body and record one reuse. Does not execute content. A linked source must retain its verdict and evidence version.", getSchema, func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var v struct {
				Code string `json:"code"`
				Key  string `json:"key"`
			}
			if json.Unmarshal(raw, &v) != nil || v.Code != "" && v.Key != "" && v.Code != v.Key {
				return actool.Errorf("supply one code or key"), nil
			}
			if v.Key != "" {
				v.Code = v.Key
			}
			if v.Code == "" {
				return actool.Errorf("code or key required"), nil
			}
			e, err := s.m.pg.KBGet(ctx, v.Code, true, fmt.Sprintf("task#%d", agent.RunInfoFrom(ctx).TaskID))
			if err != nil {
				return actool.Errorf("POC reference or current source evidence not found"), nil
			}
			return jsonResult(s.m.armorReferenceView(e))
		}),
		wrTool("kb_add", "Add reusable POC/reference material or conditional negative intelligence. Store actual applicability and evidence. Existing same-code entries are preserved; this does not execute a POC or change finding verification.", addSchema, func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var e kb.Entry
			if len(raw) > 512<<10 || json.Unmarshal(raw, &e) != nil {
				return actool.Errorf("invalid POC entry"), nil
			}
			ri := agent.RunInfoFrom(ctx)
			if e.EngagementID == "" && ri.TaskID > 0 {
				e.EngagementID = strconv.FormatInt(ri.TaskID, 10)
			}
			if err := e.ValidateAgentAdd(); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if e.SourceFindingID > 0 {
				finding, err := s.m.pg.GetFinding(e.SourceFindingID)
				if err != nil || finding == nil || finding.TaskID == nil || ri.TaskID == 0 || *finding.TaskID != ri.TaskID {
					return actool.Errorf("source finding must belong to the current task"), nil
				}
			}
			e.CreatedBy = "agent"
			saved, created, err := s.m.pg.KBInsertIfAbsent(ctx, e)
			if err != nil {
				return actool.Errorf("POC add failed or source evidence changed"), nil
			}
			return jsonResult(map[string]any{"ok": true, "code": saved.Code, "id": saved.ID, "created": created, "existing_preserved": !created})
		}),
		s.pocLibraryUpdateTool(),
	}
}

func (s *Server) pocHostTools() []actool.CoreTool {
	if s.m.pg == nil {
		return nil
	}
	out := []actool.CoreTool{}
	for _, tool := range s.pocLibraryTools() {
		row, err := s.m.pg.GetTool(tool.Name())
		if err == nil && row != nil && row.System {
			out = append(out, tool)
		}
	}
	return out
}
func (s *Server) pocReferences(ctx context.Context, key string) string {
	if key != "planner" && key != "worker" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cfg, err := s.m.pg.KBConfig(ctx)
	if err != nil || !cfg.Preflight {
		return ""
	}
	for _, name := range []string{"kb_search", "kb_get"} {
		row, err := s.m.pg.GetTool(name)
		if err != nil || row == nil || !row.System || !row.Enabled {
			return ""
		}
	}
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID <= 0 {
		return ""
	}
	s.m.mu.RLock()
	task, ok := s.m.tasks[strconv.FormatInt(ri.TaskID, 10)]
	query := ""
	if ok {
		query = task.Name + " " + task.Goal + " " + task.Description
	}
	s.m.mu.RUnlock()
	if !ok {
		return ""
	}
	if ri.IntentID > 0 {
		intentQuery, err := s.m.pg.KBIntentContext(ctx, ri.TaskID, ri.IntentID)
		if err != nil {
			return ""
		}
		// The current intent and newly identified product/asset hints take
		// precedence over the task's initial description when space is bounded.
		query = intentQuery + " " + query
	}
	query = string([]rune(query)[:min(len([]rune(query)), 2000)])
	result, err := s.searchPOCLibrary(ctx, kb.Query{Q: query, Limit: 7, SearchContent: true})
	if err != nil {
		return ""
	}
	return kb.ReferenceBlock(result)
}
func (s *Server) initPOCLibrary() {
	for _, tool := range s.pocLibraryTools() {
		existing, err := s.m.pg.GetTool(tool.Name())
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			log.Printf("[poc-library] read tool %s failed: %v", tool.Name(), err)
			continue
		}
		if existing != nil && !existing.System {
			continue
		}
		schema, _ := json.Marshal(tool.InputSchema())
		roles := []string{"worker", "planner", "pentest", "mainagent"}
		if tool.Name() == "kb_add" || tool.Name() == "kb_update" {
			roles = []string{"worker", "pentest"}
		}
		bindings, _ := json.Marshal(roles)
		if err := s.m.pg.SeedTool(tool.Name(), tool.Description(), schema, bindings); err != nil {
			log.Printf("[poc-library] seed %s failed: %v", tool.Name(), err)
		}
	}
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
				cfg, err := s.m.pg.KBConfig(ctx)
				if err == nil && cfg.Backfill && !cfg.After.IsZero() {
					_, err = s.m.pg.CaptureVerifiedPOCs(ctx, 0, cfg.After, 8)
				}
				if err != nil && ctx.Err() == nil {
					log.Printf("[poc-library] capture: %v", err)
				}
				cancel()
			}
		}
	}()
}
