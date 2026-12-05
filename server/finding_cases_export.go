package server

import (
	"bytes"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/report"
	"net/http"
	"os"
	"strconv"
	"time"
)

func (s *Server) exportFindingCase(w http.ResponseWriter, r *http.Request) {
	c, ok := s.findingCaseAccess(w, r, false)
	if !ok {
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil || version != c.Version || !c.Active {
		writeErr(w, 409, "Finding case changed; reload before exporting")
		return
	}
	format := r.URL.Query().Get("format")
	if format != "md" && format != "docx" {
		writeErr(w, 400, "Case export format must be md or docx")
		return
	}
	members, total, err := s.m.pg.FindingCaseMembers(c.ID, 1, report.MaxDOCXFindings+1)
	if err != nil {
		caseHTTPError(w, err)
		return
	}
	if total < 2 || total > report.MaxDOCXFindings {
		writeErr(w, 413, "A case export requires 2–100 original records")
		return
	}
	ids := make([]int64, len(members))
	for i, f := range members {
		ids[i] = f.ID
	}
	records, err := s.m.pg.ListFindingsForExportBounded(db.FindingFilter{}, ids, report.MaxDOCXFindings+1)
	if err != nil || len(records) != total {
		writeErr(w, 409, "Case membership changed; reload before exporting")
		return
	}
	stage, err := os.MkdirTemp("", "openai-case-export-")
	if err != nil {
		writeErr(w, 503, "Could not stage case export")
		return
	}
	defer os.RemoveAll(stage)
	if err = s.evidenceStore().StageFindingsExport(r.Context(), records, stage, false); err != nil {
		evidenceError(w, err)
		return
	}
	now := time.Now()
	var output bytes.Buffer
	contentType := "text/markdown; charset=utf-8"
	extension := "md"
	if format == "docx" {
		template, ok := s.selectedReportTemplate(w, r)
		if !ok {
			return
		}
		items := make([]report.DocxFinding, len(records))
		for i, f := range records {
			items[i] = report.DocxFinding{Finding: f}
		}
		if err = report.WriteCaseDOCX(&output, template, c, items, now); err != nil {
			writeErr(w, 422, err.Error())
			return
		}
		contentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		extension = "docx"
	} else {
		output.WriteString(report.FindingCaseMarkdown(c, records, now))
	}
	// Native finding updates invalidate the case via its version trigger.
	current, err := s.m.pg.GetFindingCase(c.ID)
	if err != nil || current == nil || !current.Active || current.Version != c.Version || current.ReportVersion != c.ReportVersion || current.Report != c.Report || current.Title != c.Title || current.Severity != c.Severity || current.SeverityReason != c.SeverityReason {
		writeErr(w, 409, "Case evidence or report changed during export; reload before retrying")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="finding-case-`+i64s(c.ID)+`.`+extension+`"`)
	_, _ = w.Write(output.Bytes())
}
