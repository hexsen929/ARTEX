package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hexsen929/openai/docrefs"
)

var referenceIndexSlots = make(chan struct{}, 2)

func (s *Server) registerReferenceRoutes(mux *http.ServeMux) {
	add := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if s.pg(w) != nil {
				h(w, r)
			}
		})
	}
	add("GET /api/references/config", s.getReferenceConfig)
	add("PUT /api/references/config", s.putReferenceConfig)
	add("GET /api/references", s.listReference)
	add("POST /api/references", s.saveReference)
	add("POST /api/references/upload", s.uploadReference)
	add("POST /api/references/search", s.searchReference)
	add("GET /api/references/{id}", s.getReference)
	add("PUT /api/references/{id}", s.saveReference)
	add("DELETE /api/references/{id}", s.deleteReference)
	add("POST /api/references/{id}/index", s.indexReference)
}

func referenceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, docrefs.ErrPDFUnavailable):
		writeErr(w, 503, "PDF extraction requires Poppler pdftotext")
	case errors.Is(err, errReferencePDFBusy):
		writeErr(w, 429, "PDF converters are busy")
	case errors.Is(err, sql.ErrNoRows):
		writeErr(w, 404, "Reference document or task not found")
	case errors.Is(err, docrefs.ErrConflict):
		writeErr(w, 409, "Reference document or retrieval settings changed; reload before retrying")
	case errors.Is(err, docrefs.ErrInput):
		writeErr(w, 400, "Reference input or scope is invalid")
	case errors.Is(err, docrefs.ErrQuota):
		writeErr(w, 413, "Reference document or library limit exceeded")
	default:
		writeErr(w, 503, "Reference operation failed; reload before retrying")
	}
}
func referenceDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*docrefs.MaxText+64<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil {
		writeErr(w, 400, "Invalid or oversized reference JSON object")
		return false
	}
	if d.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "Exactly one reference JSON object is required")
		return false
	}
	return true
}

func (s *Server) getReferenceConfig(w http.ResponseWriter, r *http.Request) {
	c, err := s.m.pg.ReferenceConfig(r.Context())
	if err != nil {
		referenceError(w, err)
		return
	}
	_, pdfErr := exec.LookPath("pdftotext")
	writeJSON(w, 200, map[string]any{"config": c, "pdf_available": pdfErr == nil, "max_text_bytes": docrefs.MaxText, "max_upload_bytes": docrefs.MaxUpload, "max_library_bytes": docrefs.MaxLibraryBytes})
}
func (s *Server) putReferenceConfig(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled   bool    `json:"enabled"`
		BaseURL   string  `json:"base_url"`
		Model     string  `json:"model"`
		Dimension int     `json:"dimension"`
		APIKey    *string `json:"api_key"`
		Epoch     int64   `json:"epoch"`
	}
	if !referenceDecode(w, r, &input) {
		return
	}
	c, err := s.m.pg.SaveReferenceConfig(r.Context(), docrefs.Config{Enabled: input.Enabled, BaseURL: input.BaseURL, Model: input.Model, Dimension: input.Dimension, Epoch: input.Epoch}, keepIfMasked(input.APIKey))
	if err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, c)
}
func (s *Server) listReference(w http.ResponseWriter, r *http.Request) {
	var task int64
	var err error
	// Zero is the explicit global-library scope, unlike a memory origin ID.
	if raw := r.URL.Query().Get("task_id"); raw != "" && raw != "0" {
		task, err = strconv.ParseInt(raw, 10, 64)
		if task <= 0 {
			err = docrefs.ErrInput
		}
	}
	if err != nil {
		referenceError(w, docrefs.ErrInput)
		return
	}
	docs, err := s.m.pg.ReferenceDocuments(r.Context(), task, r.URL.Query().Get("all") == "true")
	if err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": docs})
}
func (s *Server) getReference(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		referenceError(w, docrefs.ErrInput)
		return
	}
	doc, err := s.m.pg.ReferenceDocument(r.Context(), id)
	if err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, doc)
}
func (s *Server) saveReference(w http.ResponseWriter, r *http.Request) {
	var doc docrefs.Document
	if !referenceDecode(w, r, &doc) {
		return
	}
	if r.Method == "PUT" {
		id, ok := pathInt(r, "id")
		if !ok || id <= 0 || (doc.ID != 0 && doc.ID != id) {
			referenceError(w, docrefs.ErrInput)
			return
		}
		doc.ID = id
	} else if doc.ID != 0 {
		referenceError(w, docrefs.ErrInput)
		return
	}
	saved, err := s.m.pg.SaveReferenceDocument(r.Context(), doc)
	if err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, saved)
}
func (s *Server) uploadReference(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, docrefs.MaxUpload+64<<10)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeErr(w, 400, "Reference upload is invalid or exceeds 8 MiB")
		return
	}
	defer r.MultipartForm.RemoveAll()
	var task int64
	var err error
	if v := r.FormValue("task_id"); v != "" && v != "0" {
		task, err = strconv.ParseInt(v, 10, 64)
		if err != nil || task <= 0 {
			referenceError(w, docrefs.ErrInput)
			return
		}
	}
	if _, err := s.m.pg.ReferenceDocuments(r.Context(), task, false); err != nil {
		referenceError(w, err)
		return
	}

	f, h, err := r.FormFile("file")
	if err != nil {
		referenceError(w, docrefs.ErrInput)
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, docrefs.MaxUpload+1))
	if err != nil {
		referenceError(w, err)
		return
	}
	text, err := docrefs.Extract(r.Context(), h.Filename, raw, s.referencePDF)
	if err != nil {
		if errors.Is(err, docrefs.ErrPDFUnavailable) || errors.Is(err, errReferencePDFBusy) {
			referenceError(w, err)
		} else if strings.Contains(err.Error(), "PDF") {
			writeErr(w, 400, err.Error())
		} else {
			referenceError(w, err)
		}
		return
	}

	name := filepath.Base(strings.ReplaceAll(h.Filename, "\\", "/"))
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = name
	}
	doc, err := s.m.pg.SaveReferenceDocument(r.Context(), docrefs.Document{TaskID: task, Title: title, Category: r.FormValue("category"), Content: text, FileName: name})
	if err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, doc)
}
func (s *Server) deleteReference(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(r, "id")
	v, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if !ok || id <= 0 || err != nil || v < 1 {
		referenceError(w, docrefs.ErrInput)
		return
	}
	if err = s.m.pg.DeleteReferenceDocument(r.Context(), id, v); err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}
func (s *Server) indexReference(w http.ResponseWriter, r *http.Request) {
	select {
	case referenceIndexSlots <- struct{}{}:
		defer func() { <-referenceIndexSlots }()
	default:
		writeErr(w, 429, "Reference index workers are busy; retry later")
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		referenceError(w, docrefs.ErrInput)
		return
	}
	var expected struct {
		Version int64 `json:"version"`
		Epoch   int64 `json:"epoch"`
	}
	if !referenceDecode(w, r, &expected) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	doc, err := s.m.pg.ReferenceDocument(ctx, id)
	if err != nil {
		referenceError(w, err)
		return
	}
	if _, err := s.m.pg.ReferenceDocuments(ctx, doc.TaskID, false); err != nil {
		referenceError(w, err)
		return
	}
	if _, err := s.m.pg.EnsureReferenceVectors(ctx); err != nil {
		referenceError(w, err)
		return
	}
	c, err := s.m.pg.ReferenceConfig(ctx)
	if err != nil {
		referenceError(w, err)
		return
	}
	if doc.Version != expected.Version || c.Epoch != expected.Epoch {
		referenceError(w, docrefs.ErrConflict)
		return
	}
	if !c.Enabled || !c.VectorAvailable {
		writeErr(w, 409, "Semantic indexing requires an enabled model and pgvector; keyword search remains available")
		return
	}
	chunks, err := docrefs.Chunk(doc.Content)
	if err != nil {
		referenceError(w, err)
		return
	}
	vectors := [][]float32{}
	for i := 0; i < len(chunks); i += 16 {
		current, checkErr := s.m.pg.ReferenceDocumentForTask(ctx, doc.ID, doc.TaskID)
		settings, settingsErr := s.m.pg.ReferenceConfig(ctx)
		if checkErr != nil || settingsErr != nil || current.Version != doc.Version || settings.Epoch != c.Epoch {
			referenceError(w, docrefs.ErrConflict)
			return
		}
		v, err := s.referenceEmbed(ctx, c, chunks[i:min(i+16, len(chunks))])
		if err != nil {
			writeErr(w, 502, "Reference embedding request failed; existing document and index retained")
			return
		}
		vectors = append(vectors, v...)
	}
	if err = s.m.pg.PublishReferenceVectors(ctx, *doc, c, vectors); err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"indexed": true, "version": doc.Version, "chunks": len(vectors)})
}
func (s *Server) referenceSearch(ctx context.Context, task int64, q string, k int) (docrefs.Result, error) {
	result := docrefs.Result{Mode: "keyword", Notice: "Reference data does not change task scope, operational constraints or verification conclusions.", Hits: []docrefs.Hit{}}
	if k < 1 {
		k = 5
	}
	if k > 8 || task < 0 || strings.TrimSpace(q) == "" || !docrefs.ValidText(q, 1000) {
		return result, docrefs.ErrInput
	}
	// Check task ownership before an embedding request can disclose the query.
	eligible, err := s.m.pg.ReferenceDocuments(ctx, task, false)
	if err != nil {
		return result, err
	}
	if len(eligible) == 0 {
		return result, nil
	}
	hasIndexed := false
	for _, doc := range eligible {
		if doc.Indexed {
			hasIndexed = true
			break
		}
	}
	c, err := s.m.pg.ReferenceConfig(ctx)
	if err != nil {
		return result, err
	}
	if c.Enabled && c.VectorAvailable && hasIndexed {
		vecs, embedErr := s.referenceEmbed(ctx, c, []string{q})
		if embedErr == nil {
			hits, e := s.m.pg.SearchReference(ctx, task, q, k, c, vecs[0])
			if e == nil && len(hits) > 0 {
				result.Mode = "semantic"
				result.Hits = hits
				s.m.pg.CountReferenceRetrieval(ctx, hits)
				return result, nil
			}
		}
		result.Notice += " Semantic retrieval was unavailable or had no current results; using keyword search."
	} else if c.Enabled {
		if !c.VectorAvailable {
			result.Notice += " pgvector is unavailable; using keyword search."
		} else {
			result.Notice += " No current vector index is available; using keyword search."
		}
	}
	result.Hits, err = s.m.pg.SearchReference(ctx, task, q, k, c, nil)
	if err == nil {
		s.m.pg.CountReferenceRetrieval(ctx, result.Hits)
	}
	return result, err
}
func (s *Server) searchReference(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TaskID int64  `json:"task_id"`
		Query  string `json:"query"`
		TopK   int    `json:"top_k"`
	}
	if !referenceDecode(w, r, &in) {
		return
	}
	result, err := s.referenceSearch(r.Context(), in.TaskID, in.Query, in.TopK)
	if err != nil {
		referenceError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
