package report

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func reproductionMarkdown(r *db.Reproduction) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Saved structured reproduction\n\n")
	fmt.Fprintf(&b, "Entry point: %s\n\n", r.EntryPoint)
	for _, pre := range r.Prerequisites {
		fmt.Fprintf(&b, "- %s\n", pre)
	}
	for i, s := range r.Steps {
		fmt.Fprintf(&b, "\n### Step %d: %s\n\n", i+1, s.Title)
		for _, text := range []string{s.Request, s.Response} {
			if text != "" {
				longest, run := 2, 0
				for _, ch := range text {
					if ch == '`' {
						run++
						if run > longest {
							longest = run
						}
					} else {
						run = 0
					}
				}
				fence := strings.Repeat("`", longest+1)
				fmt.Fprintf(&b, "%stext\n%s\n%s\n\n", fence, text, fence)
			}
		}
		fmt.Fprintf(&b, "Expected: %s\n\nProof and limitations: %s\n\n", s.Expected, s.Proves)
		if len(s.TrafficIDs) > 0 {
			fmt.Fprintf(&b, "Bound traffic IDs: %s\n\n", strings.Join(s.TrafficIDs, ", "))
		}
	}
	fmt.Fprintf(&b, "Source: %s\n\n", r.Provenance)
	return b.String()
}
