package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestReportTemplateConcurrentVersionAndDeletion(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	raw := json.RawMessage(`{"name":"synthetic template","title":"Saved audit"}`)
	row, err := d.SaveReportTemplate(t.Context(), ReportTemplateRow{Body: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM report_templates WHERE id=$1`, row.ID)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := d.SaveReportTemplate(context.Background(), row); results <- err }()
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrReportTemplateConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("stale writer overwrote a newer template: %d successes %d conflicts", success, conflicts)
	}
	if err = d.DeleteReportTemplate(t.Context(), row.ID, row.Version); !errors.Is(err, ErrReportTemplateConflict) {
		t.Fatal("stale delete accepted", err)
	}
	if _, err = d.ReportTemplate(t.Context(), row.ID, row.Version); !errors.Is(err, ErrReportTemplateConflict) {
		t.Fatal("stale export template accepted", err)
	}
	if err = d.DeleteReportTemplate(t.Context(), row.ID, row.Version+1); err != nil {
		t.Fatal(err)
	}
}

func TestReproductionTrafficUnbindAndArchiveFence(t *testing.T) {
	d, task, ids := caseTestDB(t)
	fid := ids[0]
	snapshot := TrafficEvidenceSnapshot{SourceTrafficID: "synthetic-reproduction-traffic", Method: "GET", URL: "https://fixture.invalid/observed", Status: 200}
	snapshot.ID = TrafficSnapshotID(snapshot)
	if err := d.WithEvidenceTx(t.Context(), func(tx *sql.Tx) error {
		return AddFindingTrafficTx(tx, fid, []PreparedTrafficEvidence{{Ref: TrafficRef{TrafficID: snapshot.SourceTrafficID, Role: "proof"}, Snapshot: snapshot}})
	}); err != nil {
		t.Fatal(err)
	}
	flow, err := d.GetFindingTraffic(t.Context(), fid)
	if err != nil {
		t.Fatal(err)
	}
	reproduction := &Reproduction{Steps: []ReproductionStep{{Title: "Observed fixture", TrafficIDs: []string{snapshot.SourceTrafficID}}}}
	if err = d.SaveFindingReproduction(t.Context(), fid, flow.Version, reproduction); err != nil {
		t.Fatal(err)
	}
	saved, err := d.GetFinding(fid)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.EditFindingTraffic(t.Context(), fid, flow.Bindings[0].ID, saved.EvidenceVersion, nil, nil, true, nil); !errors.Is(err, ErrReproductionInUse) {
		t.Fatal("last saved source was removed", err)
	}
	if _, err = d.Exec(`UPDATE tasks SET paused=true,status='paused' WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	archive, err := d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM task_archives WHERE id=$1`, archive.ID)
	if err = d.SaveFindingReproduction(t.Context(), fid, saved.EvidenceVersion, reproduction); !errors.Is(err, ErrTaskArchiveState) {
		t.Fatal("archive queue accepted reproduction edit", err)
	}
	if _, err = d.MergeFindingCase(t.Context(), task.ID, ids[:2], "fixture case", "same observed handler", "human"); !errors.Is(err, ErrTaskArchiveState) {
		t.Fatal("archive queue accepted case merge", err)
	}
}

func TestFindingCasesArchiveRoundTripWithHumanVeto(t *testing.T) {
	d, task, ids := caseTestDB(t)
	ctx := t.Context()
	reproduction := &Reproduction{Steps: []ReproductionStep{{Title: "Saved fixture", Response: "synthetic observed output"}}}
	f, err := d.GetFinding(ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = d.SaveFindingReproduction(ctx, f.ID, f.EvidenceVersion, reproduction); err != nil {
		t.Fatal(err)
	}
	cid, err := d.MergeFindingCase(ctx, task.ID, ids[:3], "fixture grouped observations", "same observed handler", "human")
	if err != nil {
		t.Fatal(err)
	}
	if err = d.RemoveFindingCaseMember(ctx, cid, ids[2], "different code path"); err != nil {
		t.Fatal(err)
	}
	c, err := d.GetFindingCase(cid)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.UpdateFindingCaseReport(ctx, cid, c.Version, c.Title, "saved case narrative", "high", "observed impact only"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`UPDATE tasks SET paused=true,status='paused' WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	archive, err := d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM task_archives WHERE id=$1`, archive.ID)
	if err = d.UpdateFindingCaseReport(ctx, cid, c.Version, c.Title, "overwrite", "high", "fixture"); !errors.Is(err, ErrTaskArchiveState) {
		t.Fatal("archive queue accepted case report edit", err)
	}
	if _, err = d.Exec(`UPDATE task_archives SET state=$2 WHERE id=$1`, archive.ID, Archiving); err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.SnapshotTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.FormatVersion != TaskArchiveFormatVersion || snapshot.DataCounts["finding_cases"] != 1 || snapshot.DataCounts["finding_case_blocks"] == 0 {
		t.Fatal("case snapshot incomplete", snapshot.DataCounts)
	}
	if err = d.CompleteTaskArchive(archive.ID, snapshot, "synthetic-case.archive", "synthetic-checksum", 1, 1); err != nil {
		t.Fatal(err)
	}
	if hot, _ := d.GetFindingCase(cid); hot != nil {
		t.Fatal("case was not compacted")
	}
	if _, err = d.Exec(`UPDATE task_archives SET state=$2 WHERE id=$1`, archive.ID, Restoring); err != nil {
		t.Fatal(err)
	}
	original := append(json.RawMessage(nil), snapshot.Tables["finding_cases"]...)
	var rows []map[string]any
	if err = json.Unmarshal(original, &rows); err != nil {
		t.Fatal(err)
	}
	rows[0]["task_id"] = task.ID + 1
	snapshot.Tables["finding_cases"], _ = json.Marshal(rows)
	if _, err = d.RestoreTaskArchive(archive.ID, snapshot, 0); err == nil {
		t.Fatal("cross-task case restored")
	}
	snapshot.Tables["finding_cases"] = original
	if _, err = d.RestoreTaskArchive(archive.ID, snapshot, 0); err != nil {
		t.Fatal(err)
	}
	if err = d.CompleteTaskArchiveRestore(archive.ID); err != nil {
		t.Fatal(err)
	}
	restored, err := d.GetFindingCase(cid)
	if err != nil || restored.Count != 2 || restored.Report != "saved case narrative" {
		t.Fatal("case lost on restore", restored, err)
	}
	f, err = d.GetFinding(ids[0])
	if err != nil || f.Reproduction == nil || f.Reproduction.Steps[0].Response != "synthetic observed output" {
		t.Fatal("saved steps lost on restore", f, err)
	}
	if _, err = d.MergeFindingCase(ctx, task.ID, []int64{ids[0], ids[2]}, "retry", "fixture", "human"); err == nil {
		t.Fatal("restore discarded human veto")
	}
	if _, err = d.FindingCaseEvents(cid); err != nil {
		t.Fatal(err)
	}
}

func TestFindingCasesNativeCompanyFilterMatchesDistinctStatistics(t *testing.T) {
	d, task, ids := caseTestDB(t)
	var companyA, companyB int64
	for _, pair := range []struct {
		target *int64
		name   string
	}{{&companyA, "case company fixture A"}, {&companyB, "case company fixture B"}} {
		id, _, err := d.Companies().UpsertCompany(fmt.Sprintf("%s %d", pair.name, task.ID), "")
		if err != nil {
			t.Fatal(err)
		}
		*pair.target = id
		defer d.Exec(`DELETE FROM companies WHERE id=$1`, *pair.target)
	}
	assets := []int64{}
	for i, company := range []int64{companyA, companyB, companyB} {
		asset := seedTreeAsset(t, d, "ip", map[string]any{"ip": fmt.Sprintf("198.51.100.%d", 90+i), "company_id": company})
		defer d.Exec(`DELETE FROM assets WHERE id=$1`, asset)
		assets = append(assets, asset)
		raw, _ := json.Marshal([]int64{asset})
		if _, err := d.Exec(`UPDATE findings SET asset_ids=$2::jsonb WHERE id=$1`, ids[i], string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.MergeFindingCase(t.Context(), task.ID, ids[:2], "company fixture case", "same observed handler", "human"); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		company        int64
		reports, total int
	}{{companyA, 1, 1}, {companyB, 2, 2}} {
		filter := FindingFilter{TaskID: fmt.Sprint(task.ID), Company: fmt.Sprint(test.company)}
		_, count, err := d.ListFindingCases(filter, 1, 20)
		if err != nil {
			t.Fatal(err)
		}
		stats, err := d.DistinctFindingStatsForFilter(filter)
		if err != nil || stats.Reports != test.reports || stats.Total != test.total || stats.Total != count {
			t.Fatal("company-filtered list and counters diverged", stats, count, err)
		}
	}
}
