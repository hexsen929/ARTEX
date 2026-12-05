package server

import (
	"bytes"
	"net/http"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/report"
)

// Called after the normal export scope and evidence-version checks.
func writeSavedFindingsWord(w http.ResponseWriter, records []*db.DBFinding, now time.Time) {
	writeSavedFindingsWordTemplate(w, records, report.Template{Name: "Audit report"}, now)
}

func writeSavedFindingsWordTemplate(w http.ResponseWriter, records []*db.DBFinding, template report.Template, now time.Time) {
	rows := make([]report.DocxFinding, len(records))
	for i, f := range records {
		rows[i] = report.DocxFinding{Finding: f}
	}
	var file bytes.Buffer
	if err := report.WriteDOCX(&file, template, rows, now); err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "these saved records could not be exported to Word: "+err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
	w.Header().Set("Content-Disposition", `attachment; filename="findings-`+now.Format("20060102-150405")+`.docx"`)
	_, _ = w.Write(file.Bytes())
}
