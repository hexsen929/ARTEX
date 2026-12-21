package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
)

func (s *Server) taskTargetRiskList(w http.ResponseWriter, r *http.Request) {
	taskID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	task, err := s.m.pg.GetTask(taskID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "could not load task")
		return
	}
	if task == nil {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	risks, err := s.m.pg.ListTaskTargetRisks(r.Context(), taskID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"risks": risks})
}

func (s *Server) taskTargetRiskUpdate(w http.ResponseWriter, r *http.Request) {
	taskID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	var req struct {
		BusinessImpact int `json:"business_impact"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "invalid target risk update")
		return
	}
	if req.BusinessImpact < 1 || req.BusinessImpact > 5 {
		writeErr(w, 400, "business_impact must be between 1 and 5")
		return
	}
	risk, err := s.m.pg.SetTaskTargetBusinessImpact(r.Context(), taskID, r.PathValue("host"), req.BusinessImpact)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "target risk profile not found")
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"risk": risk})
}
