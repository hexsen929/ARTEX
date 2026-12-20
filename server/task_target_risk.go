package server

import (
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
