package server

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
)

func TestFindingRecordReadableInTaskContext(t *testing.T) {
	s, initial, _ := trafficEvidenceServer(t)
	finding, err := s.m.pg.GetFinding(initial.FindingID)
	if err != nil || finding == nil || finding.TaskID == nil {
		t.Fatal(finding, err)
	}
	read := workflowTool(t, s.findingCaseTools(), "get_finding_record")
	args := map[string]any{"finding_id": initial.FindingID}
	ctx := agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: *finding.TaskID})
	result := workflowCall(t, ctx, read, args, false)
	if !strings.Contains(result, `"finding_node_id"`) || !strings.Contains(result, fmt.Sprint(initial.FindingID)) {
		t.Fatal("task read lost the record or node mapping")
	}
	child, err := s.m.CreateTaskWithOptions("read inherited finding", "fixture", db.TaskCreateOptions{SourceTaskIDs: []int64{*finding.TaskID}})
	if err != nil {
		t.Fatal(err)
	}
	childID, _ := strconv.ParseInt(child.ID, 10, 64)
	t.Cleanup(func() { s.m.pg.DeleteTask(childID) })
	workflowCall(t, agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: childID}), read, args, false)
	unrelated, err := s.m.CreateTask("unrelated finding reader", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	unrelatedID, _ := strconv.ParseInt(unrelated.ID, 10, 64)
	t.Cleanup(func() { s.m.pg.DeleteTask(unrelatedID) })
	workflowCall(t, agent.WithRunInfo(t.Context(), agent.RunInfo{TaskID: unrelatedID}), read, args, true)
	workflowCall(t, t.Context(), read, args, true)
	missing := workflowCall(t, ctx, read, map[string]any{"finding_id": int64(999999999)}, true)
	if !strings.Contains(missing, "standalone") || strings.Contains(missing, "sql: no rows") {
		t.Fatal("wrong ID did not return a useful error", missing)
	}
	_, err = s.performFindingCaseTool(ctx, "merge_finding_records", findingCaseRequest{FindingID: json.RawMessage(fmt.Sprint(initial.FindingID))})
	if err == nil {
		t.Fatal("task read access enabled historical mutation tools")
	}
}

func TestFindingRecordTaskAttributionDoesNotExpandHistoricalSelection(t *testing.T) {
	s, initial, _ := trafficEvidenceServer(t)
	finding, err := s.m.pg.GetFinding(initial.FindingID)
	if err != nil || finding == nil || finding.TaskID == nil {
		t.Fatal(finding, err)
	}
	otherID, err := s.m.pg.AddFinding(*finding.TaskID, 0, "fixture", "not selected", "low", "fixture", "saved evidence", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	row, err := s.m.pg.CreateFindingCaseReview(t.Context(), *finding.TaskID, []int64{initial.FindingID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.ClaimFindingCaseReview(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx := agent.WithRunInfo(intercept.WithConvID(t.Context(), row.ConversationID), agent.RunInfo{TaskID: *finding.TaskID})
	read := workflowTool(t, s.findingCaseTools(), "get_finding_record")
	workflowCall(t, ctx, read, map[string]any{"finding_id": initial.FindingID}, false)
	workflowCall(t, ctx, read, map[string]any{"finding_id": otherID}, true)
}
