package report

import (
	"bytes"
	"github.com/hexsen929/openai/db"
	"strings"
	"testing"
	"time"
)

func TestFindingReportsCaseDOCXRetainsOriginalQualityAndSteps(t *testing.T) {
	f := docxFixtureFinding()
	f.Reproduction = &db.Reproduction{EntryPoint: "fixture.invalid/observed", Steps: []db.ReproductionStep{{Title: "Observed fixture", Request: "GET /observed-only", Response: strings.Repeat("`", 12000), Proves: "fixture observation only"}}}
	c := &db.FindingCase{ID: 7, Title: "Synthetic case", Version: 3, ReportVersion: 2, Severity: "high", Reason: "common observed handler", Report: "Saved unified narrative"}
	for _, locale := range []string{"en", "zh-CN", "tr", "vi"} {
		t.Run(locale, func(t *testing.T) {
			var out bytes.Buffer
			if err := WriteCaseDOCX(&out, Template{Name: "fixture", Locale: locale}, c, []DocxFinding{{Finding: f}}, time.Unix(0, 0)); err != nil {
				t.Fatal(err)
			}
			parts := readDOCXParts(t, out.Bytes())
			body := string(parts["word/document.xml"])
			for _, want := range []string{"Synthetic case", "missing or stale", "GET /observed-only", "Unverified", "no bound traffic evidence", docxLabel(locale, "Contents")} {
				if !strings.Contains(body, want) {
					t.Fatalf("export lost %q", want)
				}
			}
		})
	}
	if f.VerificationStatus != db.VerificationUnverified || f.PoELevel != 0 || f.EvidenceVersion != 4 || f.ReportEvidenceVersion != 3 {
		t.Fatal("case export changed original quality")
	}
}
