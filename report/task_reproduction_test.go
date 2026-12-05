package report

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
)

func TestTaskReportUsesCurrentSavedReproduction(t *testing.T) {
	r := &db.Reproduction{
		EntryPoint: "https://fixture.invalid/current", Prerequisites: []string{"synthetic account"},
		Steps:      []db.ReproductionStep{{Title: "saved observation", Request: "GET /current", Response: "fixture with ``` fence", Expected: "fixture result", Proves: "fixture only", TrafficIDs: []string{"fixture-traffic"}}},
		Provenance: "synthetic saved evidence",
	}
	// An old node snapshot must never override edits to the standalone row.
	n := reportNode(8, "high", "synthetic finding")
	var payload map[string]any
	if err := json.Unmarshal(n.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload["reproduction"] = &db.Reproduction{EntryPoint: "STALE_NODE_REPRODUCTION"}
	var err error
	n.Payload, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	md := Markdown(Input{Findings: []*db.Node{n}, Quality: map[int64]db.FindingQuality{8: {Reproduction: r}}})
	standalone := SingleFindingMarkdown(&db.DBFinding{Reproduction: r}, time.Time{})
	for _, text := range []string{r.EntryPoint, r.Prerequisites[0], r.Steps[0].Request, r.Steps[0].Response, r.Steps[0].Expected, r.Steps[0].Proves, r.Steps[0].TrafficIDs[0], r.Provenance} {
		if !strings.Contains(md, text) || !strings.Contains(standalone, text) {
			t.Errorf("reproduction detail %q absent from an export", text)
		}
	}
	if strings.Contains(md, "STALE_NODE_REPRODUCTION") {
		t.Fatal("task report rendered an outdated node snapshot")
	}
	if !strings.Contains(md, "#### Saved structured reproduction") || !strings.Contains(md, "##### Step 1: saved observation") {
		t.Fatal("reproduction must remain nested inside its task finding")
	}
	if !strings.Contains(md, "````text\nfixture with ``` fence\n````") {
		t.Fatal("saved response broke the Markdown fence")
	}
}

func TestTaskReportDoesNotInventMissingReproduction(t *testing.T) {
	for _, rows := range []map[int64]db.FindingQuality{nil, {}, {8: {}}} {
		md := Markdown(Input{Findings: []*db.Node{reportNode(8, "low", "fixture")}, Quality: rows})
		if strings.Contains(md, "Saved structured reproduction") {
			t.Fatal("missing saved steps produced a reproduction section")
		}
	}
}
