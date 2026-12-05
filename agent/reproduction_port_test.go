package agent

import (
	"encoding/json"
	"github.com/hexsen929/openai/db"
	"strings"
	"testing"
)

func TestReportFindingOptionalReproductionPreservesNativeRegistration(t *testing.T) {
	old := FindingTrafficBindingEnabled()
	SetFindingTrafficBindingEnabled(func() bool { return true })
	t.Cleanup(func() { SetFindingTrafficBindingEnabled(old) })
	d := testDB(t)
	defer d.Close()
	task, err := d.CreateTask("saved reproduction fixture", "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = d.DeleteFindingsByTask(task.ID); _ = d.DeleteTask(task.ID) }()
	ts := NewToolSet(nil, "")
	ts.ts, ts.taskID = d.Exploration(task.ExplorationID), task.ID
	for _, input := range []string{`"not an object"`, `123`, `{"steps":[]}`, `{"entry_point":"fixture.invalid","steps":[{"title":"Observed fixture","traffic_ids":["not-bound-to-this-finding"]}]}`} {
		raw := json.RawMessage(`{"vulnclass":"fixture","severity":"low","summary":"observed fixture","evidence":"synthetic actual output","reproduction":` + input + `}`)
		res, err := ts.addFinding().Call(t.Context(), raw, nil)
		if err != nil || !strings.HasPrefix(res.Flatten(), "finding recorded: ") || !strings.Contains(res.Flatten(), "omitted") {
			t.Fatal("optional steps discarded native finding or hid degradation", res.Flatten(), err)
		}
		var recorded db.RecordedFinding
		if err = json.Unmarshal([]byte(strings.SplitN(res.Flatten(), "\n", 2)[1]), &recorded); err != nil {
			t.Fatal(err)
		}
		f, err := d.GetFinding(recorded.FindingID)
		if err != nil || f == nil || f.Evidence != "synthetic actual output" || f.VerificationStatus != db.VerificationUnverified || f.PoELevel != 0 {
			t.Fatal("native finding contract changed", f, err)
		}
		if f.Reproduction != nil && len(f.Reproduction.Steps[0].TrafficIDs) > 0 {
			t.Fatal("invented source was stored")
		}
	}
}
