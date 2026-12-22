package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func evalID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid evaluation id")
		return 0, false
	}
	return id, true
}
func (s *Server) evalSamplesList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.m.pg.ListEvalSamples(r.Context(), 100)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"samples": rows})
}
func (s *Server) evalSampleCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SHA256     string `json:"sha256"`
		Kind       string `json:"kind"`
		Size       int64  `json:"size"`
		SourceKind string `json:"source_kind"`
		SourceRef  string `json:"source_ref"`
		Note       string `json:"note"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	row, err := s.m.pg.AddEvalSample(r.Context(), req.SHA256, req.Kind, req.Size, req.SourceKind, req.SourceRef, req.Note)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"sample": row})
}
func (s *Server) evalCluesList(w http.ResponseWriter, r *http.Request) {
	id, ok := evalID(w, r)
	if !ok {
		return
	}
	rows, err := s.m.pg.ListEvalClues(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"clues": rows})
}
func (s *Server) evalClueCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := evalID(w, r)
	if !ok {
		return
	}
	var req struct {
		ClueType    string `json:"clue_type"`
		Pattern     string `json:"pattern"`
		MaskedValue string `json:"masked_value"`
		Evidence    string `json:"evidence"`
		Confidence  string `json:"confidence"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	row, err := s.m.pg.AddEvalClue(r.Context(), id, req.ClueType, req.Pattern, req.MaskedValue, req.Evidence, req.Confidence)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"clue": row})
}
func (s *Server) evalClueReview(w http.ResponseWriter, r *http.Request) {
	id, ok := evalID(w, r)
	if !ok {
		return
	}
	var req struct {
		Verdict  string `json:"verdict"`
		Reviewer string `json:"reviewer"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if strings.TrimSpace(req.Reviewer) == "" {
		req.Reviewer = "operator"
	}
	clue, rule, err := s.m.pg.ReviewEvalClue(r.Context(), id, req.Verdict, req.Reviewer)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"clue": clue, "rule": rule})
}
func (s *Server) evalSampleTrust(w http.ResponseWriter, r *http.Request) {
	id, ok := evalID(w, r)
	if !ok {
		return
	}
	var req struct {
		Trust    string `json:"trust"`
		Reviewer string `json:"reviewer"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if strings.TrimSpace(req.Reviewer) == "" {
		req.Reviewer = "operator"
	}
	row, err := s.m.pg.SetEvalSampleTrust(r.Context(), id, req.Trust, req.Reviewer)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "sample not found")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"sample": row})
}
func (s *Server) evalRulesList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.m.pg.ListEvalRules(r.Context())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"rules": rows})
}
