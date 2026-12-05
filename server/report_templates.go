package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/report"
)

func (s *Server) registerFindingReportRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/report-templates", s.listReportTemplates)
	mux.HandleFunc("POST /api/report-templates", s.saveReportTemplate)
	mux.HandleFunc("PUT /api/report-templates/{id}", s.saveReportTemplate)
	mux.HandleFunc("DELETE /api/report-templates/{id}", s.deleteReportTemplate)
	mux.HandleFunc("PUT /api/exploration/findings/{id}/reproduction", s.saveFindingReproduction)
}
func reportDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 400000))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "Invalid or oversized report JSON object")
		return false
	}
	return true
}
func reportTemplateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrReportTemplateConflict):
		writeErr(w, 409, err.Error())
	case errors.Is(err, db.ErrReportTemplateQuota):
		writeErr(w, 413, err.Error())
	case errors.Is(err, db.ErrReportTemplateInput):
		writeErr(w, 400, err.Error())
	default:
		writeErr(w, 503, "Report template operation failed")
	}
}
func (s *Server) listReportTemplates(w http.ResponseWriter, r *http.Request) {
	rows, err := s.m.pg.ReportTemplates(r.Context())
	if err != nil {
		reportTemplateError(w, err)
		return
	}
	items := []report.Template{}
	for _, row := range rows {
		var template report.Template
		if json.Unmarshal(row.Body, &template) != nil || template.Validate() != nil {
			writeErr(w, 503, "Stored report template is invalid")
			return
		}
		template.ID, template.Version = row.ID, row.Version
		items = append(items, template)
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) saveReportTemplate(w http.ResponseWriter, r *http.Request) {
	var template report.Template
	if !reportDecode(w, r, &template) {
		return
	}
	if r.Method == http.MethodPut {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 || (template.ID != 0 && template.ID != id) || template.Version < 1 {
			writeErr(w, 400, "Invalid template ID or version")
			return
		}
		template.ID = id
	} else if template.ID != 0 || template.Version != 0 {
		writeErr(w, 400, "New templates cannot specify an ID or version")
		return
	}
	if err := template.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(template)
	row, err := s.m.pg.SaveReportTemplate(r.Context(), db.ReportTemplateRow{ID: template.ID, Version: template.Version, Body: raw})
	if err != nil {
		reportTemplateError(w, err)
		return
	}
	template.ID, template.Version = row.ID, row.Version
	writeJSON(w, 200, template)
}
func (s *Server) deleteReportTemplate(w http.ResponseWriter, r *http.Request) {
	id, e1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	version, e2 := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if e1 != nil || e2 != nil || id < 1 || version < 1 {
		writeErr(w, 400, "Invalid template ID or version")
		return
	}
	if err := s.m.pg.DeleteReportTemplate(r.Context(), id, version); err != nil {
		reportTemplateError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}
func (s *Server) selectedReportTemplate(w http.ResponseWriter, r *http.Request) (report.Template, bool) {
	template := report.Template{Name: "Audit report"}
	q := r.URL.Query()
	if !q.Has("template_id") && !q.Has("template_version") {
		return template, true
	}
	id, e1 := strconv.ParseInt(q.Get("template_id"), 10, 64)
	version, e2 := strconv.ParseInt(q.Get("template_version"), 10, 64)
	if e1 != nil || e2 != nil || id < 1 || version < 1 {
		writeErr(w, 400, "Invalid template ID or version")
		return template, false
	}
	row, err := s.m.pg.ReportTemplate(r.Context(), id, version)
	if err != nil {
		reportTemplateError(w, err)
		return template, false
	}
	if json.Unmarshal(row.Body, &template) != nil || template.Validate() != nil {
		writeErr(w, 503, "Stored report template is invalid")
		return template, false
	}
	template.ID, template.Version = row.ID, row.Version
	return template, true
}
func (s *Server) saveFindingReproduction(w http.ResponseWriter, r *http.Request) {
	id, ok := s.findingTrafficAccess(w, r, true)
	if !ok {
		return
	}
	var input struct {
		EvidenceVersion int64            `json:"evidence_version"`
		Reproduction    *db.Reproduction `json:"reproduction"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	if err := s.m.pg.SaveFindingReproduction(r.Context(), id, input.EvidenceVersion, input.Reproduction); err != nil {
		if errors.Is(err, db.ErrReproduction) {
			writeErr(w, 400, err.Error())
		} else {
			evidenceError(w, err)
		}
		return
	}
	f, err := s.m.pg.GetFinding(id)
	if err != nil || f == nil {
		writeErr(w, 503, "Saved reproduction could not be reloaded; refresh the finding")
		return
	}
	writeJSON(w, 200, findingFromDB(f, s.resolveAssetIDs(f.AssetIDs)))
}

// Extend only the missing optional field of a built-in tool. Operator edits,
// descriptions, defaults, enabled state and role bindings remain authoritative.
func (s *Server) seedReproductionSchema() {
	row, err := s.m.pg.GetTool("report_finding")
	if err != nil || row == nil || !row.System {
		return
	}
	var schema map[string]any
	if json.Unmarshal(row.Schema, &schema) != nil {
		return
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}
	if _, exists := props["reproduction"]; exists {
		return
	}
	props["reproduction"] = agent.ReproductionSchema()
	raw, err := json.Marshal(schema)
	if err != nil {
		return
	}
	_, _ = s.m.pg.Exec(`UPDATE tools SET schema=$2::jsonb WHERE key=$1 AND system AND schema=$3::jsonb`, "report_finding", string(raw), string(row.Schema))
}
