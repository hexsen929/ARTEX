package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/honeydetect"
)

func TestHoneypotSignalPersistenceScopeAndSourceIsolation(t *testing.T) {
	d, as, _ := testSetup(t)
	defer d.Close()
	task, err := d.CreateTask("synthetic passive signal fixture", "synthetic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.DeleteTask(task.ID)
	id, err := as.UpsertHTTPService(UpsertHTTPServiceReq{URL: fmt.Sprintf("https://signal-%d.invalid/", time.Now().UnixNano()), TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAsset(d, id)
	body := "My Resource/ PRIVATE_SYNTHETIC_BODY_FIXTURE"
	a := honeydetect.Evaluate(honeydetect.ServiceView{Body: &body})
	if err := as.SaveHoneypotAssessment(t.Context(), id, "agent_reported", a); err != nil {
		t.Fatal(err)
	}
	if err := as.SaveHoneypotAssessment(t.Context(), id, "http_enrichment", honeydetect.Evaluate(honeydetect.ServiceView{})); err != nil {
		t.Fatal(err)
	}
	items, err := as.HoneypotSignalsByTask(t.Context(), task.ID, 20)
	if err != nil || len(items) != 1 || items[0].Score != a.Score || len(items[0].Signals) != 2 {
		t.Fatalf("source assessment lost: %+v %v", items, err)
	}
	raw, _ := json.Marshal(items)
	if strings.Contains(string(raw), "PRIVATE_SYNTHETIC_BODY_FIXTURE") {
		t.Fatal("raw body leaked to stored/read assessment")
	}
	other, err := as.HoneypotSignalsByTask(t.Context(), task.ID+10000000, 20)
	if err != nil || len(other) != 0 {
		t.Fatalf("task scope leak: %+v %v", other, err)
	}
	empty := ""
	if err := as.SaveHoneypotAssessment(t.Context(), id, "agent_reported", honeydetect.Evaluate(honeydetect.ServiceView{Body: &empty})); err != nil {
		t.Fatal(err)
	}
	items, err = as.HoneypotSignalsByAssetIDs(t.Context(), []int64{id})
	if err != nil || len(items) != 1 || items[0].Status != "no_signature_match" || items[0].Score != 0 {
		t.Fatalf("latest source observation not replaced honestly: %+v %v", items, err)
	}
	if unknown, err := as.UnassessedHoneypotServicesByTask(t.Context(), task.ID); err != nil || unknown != 0 {
		t.Fatal(unknown, err)
	}
	deleteAsset(d, id)
	var count int
	if err := d.QueryRow(`SELECT count(*) FROM asset_honeypot_signals WHERE asset_id=$1`, id).Scan(&count); err != nil || count != 0 {
		t.Fatal("asset deletion left signals", count, err)
	}
}

func TestHoneypotAssessmentRejectsInvalidWrites(t *testing.T) {
	d, as, _ := testSetup(t)
	defer d.Close()
	a := honeydetect.Evaluate(honeydetect.ServiceView{})
	for _, source := range []string{"", "arbitrary_source"} {
		if err := as.SaveHoneypotAssessment(t.Context(), 1, source, a); !errors.Is(err, ErrHoneypotAssessment) {
			t.Fatal("invalid source accepted", err)
		}
	}
	a.Score = math.NaN()
	if err := as.SaveHoneypotAssessment(t.Context(), 1, "agent_reported", a); !errors.Is(err, ErrHoneypotAssessment) {
		t.Fatal("invalid score accepted", err)
	}
}
