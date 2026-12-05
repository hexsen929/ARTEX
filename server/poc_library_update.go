package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/kb"
)

type pocUpdateRequest struct {
	Code              string        `json:"code"`
	ExpectedUpdatedAt string        `json:"expected_updated_at"`
	Patch             kb.EntryPatch `json:"patch"`
}

func (s *Server) pocLibraryUpdate(w http.ResponseWriter, r *http.Request) {
	if s.pg(w) == nil {
		return
	}
	var req pocUpdateRequest
	if !pocDecode(w, r, &req) {
		return
	}
	existing, err := s.m.pg.KBGet(r.Context(), req.Code, false, "")
	if err != nil {
		pocError(w, err)
		return
	}
	_, timestampErr := time.Parse(time.RFC3339Nano, req.ExpectedUpdatedAt)
	if _, err = kb.ApplyPatch(existing, req.Patch); err != nil || timestampErr != nil || req.Code != existing.Code {
		writeErr(w, 400, "supply expected_updated_at from the current entry and a valid editorial patch")
		return
	}
	saved, err := s.m.pg.KBUpdate(r.Context(), req.Code, req.ExpectedUpdatedAt, req.Patch)
	if err != nil {
		pocError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "code": saved.Code, "id": saved.ID, "updated": true, "updated_at": saved.UpdatedAt})
}

func (s *Server) pocLibraryUpdateTool() actool.CoreTool {
	properties := map[string]any{}
	for _, field := range kb.EditableFields() {
		properties[field] = strParam(field)
	}
	properties["verified"] = map[string]any{"type": "boolean"}
	patchSchema := objSchema(properties)
	patchSchema["additionalProperties"] = false
	patchSchema["minProperties"] = 1
	schema := objSchema(map[string]any{
		"code":                strParam("Exact stable code from kb_get"),
		"expected_updated_at": strParam("Exact updated_at returned by the latest kb_get; prevents overwriting concurrent edits"),
		"patch":               patchSchema,
	}, "code", "expected_updated_at", "patch")
	schema["additionalProperties"] = false
	return wrTool("kb_update", "Explicitly merge selected editorial fields into an existing reference after kb_get. Supply its exact updated_at and only intended changes. Preserves other fields, attribution, reuse counters and source evidence links; a concurrent edit rejects the update. kb_add and imports never merge.", schema, func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
		var req pocUpdateRequest
		if len(raw) > 512<<10 || json.Unmarshal(raw, &req) != nil {
			return actool.Errorf("invalid knowledge update"), nil
		}
		existing, err := s.m.pg.KBGet(ctx, req.Code, false, "")
		if err != nil {
			return actool.Errorf("knowledge entry or current source evidence not found"), nil
		}
		if _, err = kb.ApplyPatch(existing, req.Patch); err != nil {
			return actool.Errorf("invalid editorial patch: " + err.Error()), nil
		}
		if existing.SourceFindingID > 0 {
			finding, err := s.m.pg.GetFinding(existing.SourceFindingID)
			taskID := agent.RunInfoFrom(ctx).TaskID
			if err != nil || finding == nil || finding.TaskID == nil || taskID <= 0 || *finding.TaskID != taskID {
				return actool.Errorf("source-linked entry must belong to the current task"), nil
			}
		}
		saved, err := s.m.pg.KBUpdate(ctx, req.Code, req.ExpectedUpdatedAt, req.Patch)
		if errors.Is(err, db.ErrKBEditConflict) || errors.Is(err, db.ErrKBSourceStale) {
			return actool.Errorf(err.Error()), nil
		}
		if err != nil {
			return actool.Errorf("knowledge update failed; use an exact code, current expected_updated_at and valid editorial patch"), nil
		}
		return jsonResult(map[string]any{"ok": true, "code": saved.Code, "id": saved.ID, "updated": true, "updated_at": saved.UpdatedAt})
	})
}
