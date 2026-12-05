package server

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
)

func TestSavedFindingsWordDownload(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w := httptest.NewRecorder()
	writeSavedFindingsWord(w, []*db.DBFinding{{ID: 1, Name: "Audit fixture"}}, now)
	if w.Code != http.StatusOK || w.Header().Get("Content-Disposition") != `attachment; filename="findings-20260102-030405.docx"` ||
		w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Type"), "wordprocessingml") {
		t.Fatalf("incorrect Word download: status=%d headers=%v", w.Code, w.Header())
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	part, err := z.Open("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_ = part.Close()
}

func TestSavedFindingsWordInvalidRecordIsNotAnAttachment(t *testing.T) {
	w := httptest.NewRecorder()
	writeSavedFindingsWord(w, []*db.DBFinding{nil}, time.Unix(0, 0))
	if w.Code != http.StatusUnprocessableEntity || w.Header().Get("Content-Disposition") != "" ||
		bytes.HasPrefix(w.Body.Bytes(), []byte("PK")) {
		t.Fatalf("expected an error, not a partial download: %d", w.Code)
	}
}

func TestSavedFindingsWordSelectionLimitBeforeDB(t *testing.T) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/exploration/findings/export?scope=selected&format=docx&ids="+strings.Repeat("1,", 100)+"2", nil)
	// No DB or evidence store is present: validation has to finish before either is accessed.
	new(Server).findingsExport(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || w.Header().Get("Content-Disposition") != "" {
		t.Fatalf("expected bounded rejection, got %d (%v)", w.Code, w.Header())
	}
}
