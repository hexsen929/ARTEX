package db

import (
	"fmt"
	"testing"
	"time"
)

func TestTargetRiskResponsesRaiseAndGraduallyLowerHostProfile(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTask(fmt.Sprintf("target-risk-%d", time.Now().UnixNano()), "observe host response", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()

	if changed, err := d.RecordTargetRiskResponse(t.Context(), task.ID, "HTTPS://Example.COM:443/path", 403); err != nil || !changed {
		t.Fatalf("first defense signal changed=%v err=%v", changed, err)
	}
	if _, err := d.RecordTargetRiskResponse(t.Context(), task.ID, "example.com", 429); err != nil {
		t.Fatal(err)
	}
	if changed, err := d.RecordTargetRiskResponse(t.Context(), task.ID, "example.com", 503); err != nil || changed {
		t.Fatalf("temporary 5xx changed risk=%v err=%v", changed, err)
	}
	for range 10 {
		if _, err := d.RecordTargetRiskResponse(t.Context(), task.ID, "example.com", 200); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := d.ListTaskTargetRisks(t.Context(), task.ID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("risks=%+v err=%v", rows, err)
	}
	risk := rows[0]
	if risk.Host != "example.com" || risk.ResponseLevel != 4 || risk.DiscoveryRisk != 55 || risk.SignalCount != 12 {
		t.Fatalf("risk=%+v, want normalized host, risk 4/55, count 12", risk)
	}
	updated, err := d.SetTaskTargetBusinessImpact(t.Context(), task.ID, "https://EXAMPLE.com:443/path", 5)
	if err != nil || updated.BusinessImpact != 5 || updated.Host != "example.com" {
		t.Fatalf("business-impact update=%+v err=%v", updated, err)
	}
}
