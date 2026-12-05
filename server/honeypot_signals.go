package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/hexsen929/openai/honeydetect"
)

func (s *Server) registerHoneypotSignalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/honeypot-signals", s.taskHoneypotSignals)
	mux.HandleFunc("GET /api/assets/honeypot-signals", s.assetBatchHoneypotSignals)
	mux.HandleFunc("GET /api/assets/{id}/honeypot-signals", s.assetHoneypotSignals)
}

func (s *Server) taskHoneypotSignals(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	task, err := pg.GetTask(id)
	if err != nil {
		extensionError(w, err)
		return
	}
	if task == nil {
		writeErr(w, 404, "task not found")
		return
	}
	items, err := pg.Assets().HoneypotSignalsByTask(r.Context(), id, 100)
	if err != nil {
		extensionError(w, err)
		return
	}
	unknown, err := pg.Assets().UnassessedHoneypotServicesByTask(r.Context(), id)
	if err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "limit": 100, "unassessed_services": unknown, "caveat": honeydetect.Caveat})
}

func (s *Server) assetHoneypotSignals(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "invalid asset id")
		return
	}
	assets, err := pg.Assets().GetByIDs([]int64{id})
	if err != nil {
		extensionError(w, err)
		return
	}
	if len(assets) == 0 {
		writeErr(w, 404, "asset not found")
		return
	}
	items, err := pg.Assets().HoneypotSignalsByAssetIDs(r.Context(), []int64{id})
	if err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "caveat": honeydetect.Caveat})
}

func (s *Server) assetBatchHoneypotSignals(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	parts := strings.Split(r.URL.Query().Get("ids"), ",")
	if len(parts) == 0 || len(parts) > 200 {
		writeErr(w, 400, "expected 1-200 asset ids")
		return
	}
	ids := make([]int64, 0, len(parts))
	seen := map[int64]bool{}
	for _, part := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id <= 0 {
			writeErr(w, 400, "invalid asset ids")
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	items, err := pg.Assets().HoneypotSignalsByAssetIDs(r.Context(), ids)
	if err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "caveat": honeydetect.Caveat})
}
