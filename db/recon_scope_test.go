package db

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestReconScopeSamplesNormalizeAndBound(t *testing.T) {
	network, ips, err := normalizeReconSamples("10.42.3.9/24", []string{"10.42.3.9", "10.42.3.2", "10.42.3.9", "10.42.4.1", "bad"})
	if err != nil || network != "10.42.3.0/24" || !reflect.DeepEqual(ips, []string{"10.42.3.2", "10.42.3.9"}) {
		t.Fatalf("%s %#v %v", network, ips, err)
	}
	for _, network := range []string{"0.0.0.0/0", "10.0.0.0/8", "::/0", "bad"} {
		if _, _, err := normalizeReconSamples(network, []string{"10.42.3.9"}); err == nil {
			t.Fatalf("accepted broad/invalid network %s", network)
		}
	}
	if _, _, err := normalizeReconSamples("127.0.0.0/24", []string{"127.0.0.1"}); err == nil {
		t.Fatal("loopback accepted")
	}
}

func TestReconScopeDecisionAtomicAndSeparateFromTargetPins(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTask("synthetic passive recon", "synthetic coverage proposal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	store := NewSessionStore(d, []byte("synthetic-recon-key"))
	sessionID, err := store.Create(context.Background(), &SessionRecord{Kind: "http_php", URL: "https://fixture.invalid/endpoint", Secret: []byte(`{}`), CreatedByTask: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM sessions WHERE id=$1`, sessionID)
	for attempt := 0; attempt < 2; attempt++ {
		created, err := d.UpsertReconScopeSuggestion(context.Background(), task.ID, sessionID, "10.42.3.0/24", []string{"10.42.3.9"})
		if err != nil || created != (attempt == 0) {
			t.Fatalf("created=%v err=%v", created, err)
		}
	}
	rows, err := d.ReconScopeSuggestions(context.Background(), task.ID, false)
	if err != nil || len(rows) != 1 || rows[0].Hits != 2 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	row := rows[0]
	if _, err := d.DecideReconScopeSuggestion(context.Background(), task.ID+999999, row.ID, true, "fixture", "local"); !IsReconScopeMissing(err) {
		t.Fatalf("cross-task result: %v", err)
	}
	if _, err := d.DecideReconScopeSuggestion(context.Background(), task.ID, row.ID, true, "fixture", "local"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DecideReconScopeSuggestion(context.Background(), task.ID, row.ID, true, "fixture", "local"); err != nil {
		t.Fatal("idempotency:", err)
	}
	if _, err := d.DecideReconScopeSuggestion(context.Background(), task.ID, row.ID, false, "fixture", "local"); !errors.Is(err, ErrReconScopeConflict) {
		t.Fatalf("conflicting decision=%v", err)
	}
	scope, err := d.Assets().ListTaskScope(task.ID)
	if err != nil || len(scope) != 1 || scope[0].Net != "10.42.3.0/24" || scope[0].Source != "manual" {
		t.Fatalf("scope=%+v err=%v", scope, err)
	}
	pins, err := d.ListTargetPins(TargetScopeRef{TaskID: task.ID})
	if err != nil || len(pins) != 0 {
		t.Fatalf("coverage decision created pins: %+v %v", pins, err)
	}
}
