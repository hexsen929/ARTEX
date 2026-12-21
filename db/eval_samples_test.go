package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestEvalSamplesKeepOnlyHashesMaskCluesAndPromoteByEvidence(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	suffix := fmt.Sprint(time.Now().UnixNano())
	makeSample := func(i int64, source string) *EvalSample {
		raw := []byte(fmt.Sprintf("fixture-%s-%d", suffix, i))
		sum := sha256.Sum256(raw)
		row, err := d.AddEvalSample(context.Background(), hex.EncodeToString(sum[:]), "http-response", int64(len(raw)), source, fmt.Sprintf("fixture://%s/%d", suffix, i), "synthetic test fixture")
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	samples := []*EvalSample{makeSample(1, "fixture-a"), makeSample(2, "fixture-b"), makeSample(3, "fixture-c"), makeSample(4, "fixture-d"), makeSample(5, "fixture-e")}
	defer func() {
		for _, sample := range samples {
			_, _ = d.Exec(`DELETE FROM eval_samples WHERE id=$1`, sample.ID)
		}
	}()
	if _, err := d.SetEvalSampleTrust(context.Background(), samples[0].ID, "t1", "operator"); err == nil {
		t.Fatal("sample without verified clue promoted to t1")
	}
	for _, sample := range samples {
		if _, err := d.AddEvalClue(context.Background(), sample.ID, "response-marker", "stable-classifier-pattern", "[masked]", "matching marker in synthetic fixture", "observed"); err != nil {
			t.Fatal(err)
		}
		var clueID int64
		if err := d.QueryRow(`SELECT id FROM eval_clues WHERE sample_id=$1`, sample.ID).Scan(&clueID); err != nil {
			t.Fatal(err)
		}
		clue, rule, err := d.ReviewEvalClue(context.Background(), clueID, "verified", "operator")
		if err != nil || clue.Verdict != "verified" {
			t.Fatalf("clue=%+v err=%v", clue, err)
		}
		if sample.ID != samples[len(samples)-1].ID && rule.Status != "candidate" {
			t.Fatalf("rule activated too early: %+v", rule)
		}
		if sample.ID == samples[len(samples)-1].ID && (rule.Status != "active" || rule.Support != 5 || rule.Precision != 1) {
			t.Fatalf("rule failed promotion threshold: %+v", rule)
		}
	}
	if _, err := d.SetEvalSampleTrust(context.Background(), samples[0].ID, "t1", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetEvalSampleTrust(context.Background(), samples[0].ID, "t2", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddEvalClue(context.Background(), samples[0].ID, "credential", "password=super-secret", "", "unsafe secret example", "observed"); err == nil || !strings.Contains(err.Error(), "redact") {
		t.Fatalf("raw clue secret was accepted: %v", err)
	}
	if _, err := d.AddEvalClue(context.Background(), samples[0].ID, "response-marker", "observed password = super-secret", "", "credential appeared in tool output", "observed"); err == nil || !strings.Contains(err.Error(), "redact") {
		t.Fatalf("raw credential embedded in ordinary clue was accepted: %v", err)
	}
}
