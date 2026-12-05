package report

import (
	"fmt"
	"github.com/hexsen929/openai/db"
	"io"
	"strings"
	"time"
)

// A case is an editorial grouping. Its severity and prose never replace the
// base verification/proof/evidence fields of its original finding records.
func findingCaseHeader(c *db.FindingCase) string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Finding case #%d: %s\n\n", c.ID, c.Title)
	fmt.Fprintf(&out, "Case version: %d; report version: %d.\n\n", c.Version, c.ReportVersion)
	fmt.Fprintf(&out, "Grouping reason: %s\n\nUnified severity: %s\n\nSeverity rationale: %s\n\n", c.Reason, nz(c.Severity, "not assessed"), c.SeverityReason)
	out.WriteString("Grouping does not verify a finding or increase its proof level. Each original record retains its own verification and evidence state.\n\n")
	if c.Report == "" || c.Version != c.ReportVersion {
		out.WriteString("**The unified report is missing or stale. Review the original evidence below before using this case.**\n\n")
	}
	if c.Report != "" {
		out.WriteString(detailedReportFull(c.Report, "## Unified case report"))
	}
	return out.String()
}
func FindingCaseMarkdown(c *db.FindingCase, fs []*db.DBFinding, now time.Time) string {
	return findingCaseHeader(c) + "\n## Original finding records\n\n" + FindingsMarkdown(fs, now)
}
func WriteCaseDOCX(w io.Writer, t Template, c *db.FindingCase, fs []DocxFinding, now time.Time) error {
	if c == nil {
		return db.ErrFindingNotFound
	}
	return writeDOCX(w, t, fs, now, findingCaseHeader(c))
}
