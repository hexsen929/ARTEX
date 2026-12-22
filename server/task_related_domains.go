package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/hexsen929/openai/db"
)

func (s *Server) taskRelatedDomainList(w http.ResponseWriter, r *http.Request) {
	taskID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	task, err := s.m.pg.GetTask(taskID)
	if err != nil {
		writeErr(w, 500, "could not load task")
		return
	}
	if task == nil {
		writeErr(w, 404, "task not found")
		return
	}
	rows, err := s.m.pg.ListRelatedDomainSuggestions(r.Context(), taskID, r.URL.Query().Get("all") == "1")
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": rows, "target_pins_unchanged": true})
}

func (s *Server) taskRelatedDomainDecide(w http.ResponseWriter, r *http.Request) {
	taskID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	suggestionID, err := strconv.ParseInt(r.PathValue("suggestionID"), 10, 64)
	if err != nil || suggestionID <= 0 {
		writeErr(w, 400, "invalid suggestion id")
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if !decodeConversationRequest(w, r, &req) {
		return
	}
	if req.Action != "approve" && req.Action != "dismiss" {
		writeErr(w, 400, "action must be approve or dismiss")
		return
	}
	done, err := s.beginIntranetTaskOperation(taskID)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	defer done()
	row, err := s.m.pg.DecideRelatedDomainSuggestion(r.Context(), taskID, suggestionID, req.Action == "approve")
	if errors.Is(err, db.ErrRelatedDomainDecisionConflict) {
		writeErr(w, 409, err.Error())
		return
	}
	if db.IsRelatedDomainSuggestionMissing(err) {
		writeErr(w, 404, "related-domain suggestion unavailable")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"item": row, "target_pins_unchanged": true})
}
