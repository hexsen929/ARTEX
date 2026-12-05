package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/hexsen929/openai/db"
)

// These routes are registered on the existing authenticated management mux.
// They neither replace task test accounts nor add agent/remote-control tools.
func (s *Server) registerCredentialInventoryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/credential-inventory", s.credentialInventoryList)
	mux.HandleFunc("POST /api/credential-inventory", s.credentialInventoryCreate)
	mux.HandleFunc("GET /api/credential-inventory/{id}", s.credentialInventoryGet)
	mux.HandleFunc("PATCH /api/credential-inventory/{id}", s.credentialInventoryUpdate)
	mux.HandleFunc("DELETE /api/credential-inventory/{id}", s.credentialInventoryDelete)
	mux.HandleFunc("POST /api/credential-inventory/{id}/verification", s.credentialInventoryVerify)
	mux.HandleFunc("POST /api/credential-inventory/reuse-plan", s.credentialInventoryPlan)
}

// Every operation, including reads, requires an explicit task and participates
// in the task lifecycle fence. DB methods also lock and recheck the task so a
// stale manual request cannot race an archive/delete or cross task boundaries.
func (s *Server) credentialInventoryOperation(w http.ResponseWriter, r *http.Request) (int64, func(), bool) {
	taskID, err := s.intranetWorkspaceScope(r, true)
	if err != nil {
		writeIntranetScopeError(w, err)
		return 0, nil, false
	}
	done, err := s.beginIntranetTaskOperation(taskID)
	if err != nil {
		writeErr(w, http.StatusConflict, "任务正在归档或删除，暂不接受凭据台账操作")
		return 0, nil, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return taskID, done, true
}

func writeCredentialInventoryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrCapturedCredentialInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrCapturedCredentialNotFound):
		writeErr(w, http.StatusNotFound, "当前任务中不存在该凭据台账条目")
	case errors.Is(err, db.ErrCapturedCredentialUnavailable):
		writeErr(w, http.StatusConflict, "任务已归档、删除或正在处理生命周期操作")
	default:
		writeErr(w, http.StatusInternalServerError, "凭据台账操作失败")
	}
}

// Reject unknown fields, trailing documents and oversized bodies. In
// particular, create/update cannot silently accept a forged verified flag.
func decodeCredentialInventory(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	err := dec.Decode(out)
	if err == nil {
		var extra any
		if e := dec.Decode(&extra); !errors.Is(e, io.EOF) {
			err = errors.New("request must contain one JSON object")
		}
	}
	if err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			writeErr(w, http.StatusRequestEntityTooLarge, "凭据台账请求过大")
		} else {
			writeErr(w, http.StatusBadRequest, "凭据台账请求必须为合法 JSON，且只能包含声明的字段")
		}
		return false
	}
	return true
}

func credentialInventoryPagination(r *http.Request) (int, int, error) {
	parse := func(key string, fallback, maximum int) (int, error) {
		values, exists := r.URL.Query()[key]
		if !exists {
			return fallback, nil
		}
		if len(values) != 1 {
			return 0, db.ErrCapturedCredentialInvalid
		}
		value, err := strconv.Atoi(values[0])
		if err != nil || value < 0 || value > maximum || (key == "limit" && value == 0) {
			return 0, db.ErrCapturedCredentialInvalid
		}
		return value, nil
	}
	limit, err := parse("limit", 50, 100)
	if err != nil {
		return 0, 0, err
	}
	offset, err := parse("offset", 0, 1000000)
	return limit, offset, err
}

func (s *Server) credentialInventoryList(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	limit, offset, err := credentialInventoryPagination(r)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	page, err := s.m.pg.ListCapturedCredentials(r.Context(), taskID, limit, offset)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) credentialInventoryCreate(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	var input db.CapturedCredentialInput
	if !decodeCredentialInventory(w, r, &input) {
		return
	}
	item, err := s.m.pg.CreateCapturedCredential(r.Context(), taskID, input)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) credentialInventoryGet(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 必须为正整数")
		return
	}
	item, err := s.m.pg.CapturedCredential(r.Context(), taskID, id)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) credentialInventoryUpdate(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 必须为正整数")
		return
	}
	var patch db.CapturedCredentialPatch
	if !decodeCredentialInventory(w, r, &patch) {
		return
	}
	item, err := s.m.pg.UpdateCapturedCredential(r.Context(), taskID, id, patch)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) credentialInventoryVerify(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 必须为正整数")
		return
	}
	var input struct {
		Verified *bool `json:"verified"`
	}
	if !decodeCredentialInventory(w, r, &input) {
		return
	}
	if input.Verified == nil {
		writeErr(w, http.StatusBadRequest, "verified 必须明确填写 true 或 false")
		return
	}
	item, err := s.m.pg.SetCapturedCredentialVerified(r.Context(), taskID, id, *input.Verified)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) credentialInventoryDelete(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "id 必须为正整数")
		return
	}
	if err := s.m.pg.DeleteCapturedCredential(r.Context(), taskID, id); err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) credentialInventoryPlan(w http.ResponseWriter, r *http.Request) {
	taskID, done, ok := s.credentialInventoryOperation(w, r)
	if !ok {
		return
	}
	defer done()
	var target db.CredentialSuggestionTarget
	if !decodeCredentialInventory(w, r, &target) {
		return
	}
	page, err := s.m.pg.CapturedCredentialPlanCandidates(r.Context(), taskID, target)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	items, err := db.CredentialReuseSuggestions(taskID, target, page.Items)
	if err != nil {
		writeCredentialInventoryError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total_candidates": page.Total, "truncated": page.Total > len(page.Items), "actions_taken": 0})
}
