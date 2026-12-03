package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCapturedCredentialInputKeepsSensitiveWhitespaceAndRejectsURLs(t *testing.T) {
	in, err := (CapturedCredentialInput{Kind: " PASSWORD ", Domain: "CORP.Example.", Username: " user ", Secret: " secret \n", Note: "private fixture"}).normalized(7)
	if err != nil || in.Domain != "corp.example" || in.Secret != " secret \n" || in.Username != " user " || in.SourceTaskID != 7 {
		t.Fatalf("normalization changed sensitive values: %#v %v", in, err)
	}
	for _, domain := range []string{"https://user:secret@fixture.invalid/path", "fixture.invalid?token=secret", "fixture.invalid/path", "foo..invalid"} {
		if _, err := NormalizeCredentialDomain(domain); !errors.Is(err, ErrCapturedCredentialInvalid) {
			t.Fatalf("access-bearing or invalid domain accepted: %q", domain)
		}
	}
	for _, input := range []CapturedCredentialInput{
		{Kind: "password", Domain: "fixture.invalid", Secret: "fixture", SourceTaskID: 8},
		{Kind: "password", Domain: "fixture.invalid"},
		{Kind: "password", Domain: "fixture.invalid", Secret: "fixture", SourceSessionID: -1},
	} {
		if _, err := input.normalized(7); !errors.Is(err, ErrCapturedCredentialInvalid) {
			t.Fatalf("invalid inventory input accepted: %#v %v", input, err)
		}
	}
}

func TestCredentialReuseSuggestionsUseOnlyExplicitSameTaskMetadata(t *testing.T) {
	asset := int64(5)
	items := []CapturedCredential{
		{ID: 1, TaskID: 7, Domain: "corp.invalid"},
		{ID: 2, TaskID: 7, Domain: "corp.invalid", SourceHostAssetID: &asset, Verified: true},
		{ID: 3, TaskID: 8, Domain: "corp.invalid", SourceHostAssetID: &asset, Verified: true},
		{ID: 4, TaskID: 7, Domain: "sub.corp.invalid", Verified: true},
		{ID: 5, TaskID: 7, Domain: "other.invalid", SourceHostAssetID: &asset},
	}
	out, err := CredentialReuseSuggestions(7, CredentialSuggestionTarget{Domain: "CORP.invalid.", AssetID: asset}, items)
	if err != nil || len(out) != 3 || out[0].CredentialID != 2 || out[0].Score != 100 || out[1].CredentialID != 5 || out[1].Score != 80 || out[2].CredentialID != 1 || out[2].Score != 60 {
		t.Fatalf("unexpected suggestions: %#v, %v", out, err)
	}
	for _, suggestion := range out {
		if suggestion.TaskID != 7 || suggestion.CredentialID == 3 || suggestion.CredentialID == 4 {
			t.Fatal("suggestions crossed tasks or inferred a child domain", suggestion)
		}
	}
	if _, err := CredentialReuseSuggestions(7, CredentialSuggestionTarget{}, items); !errors.Is(err, ErrCapturedCredentialInvalid) {
		t.Fatal("an implicit target was accepted", err)
	}
	registered := false
	for _, column := range secretColumns {
		if column == colCapturedCredentialSecret && column.aad() == "credential_inventory.secret" {
			registered = true
		}
	}
	if !registered {
		t.Fatal("inventory ciphertext is missing from base encryption rotation/backfill registry")
	}
}

func capturedCredentialFixture(t *testing.T) (*DB, *Task, *Task) {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	first, err := d.CreateTask("inventory fixture", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(first.ID) })
	second, err := d.CreateTask("other inventory fixture", "synthetic evidence", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(second.ID) })
	return d, first, second
}

func TestCapturedCredentialCRUDEncryptsPayloadAndScopesEveryOperation(t *testing.T) {
	d, first, second := capturedCredentialFixture(t)
	ctx := context.Background()
	input := CapturedCredentialInput{Kind: "password", Domain: "inventory.fixture.invalid", Username: "fixture-sensitive-user", Secret: " fixture-sensitive-secret \n", Note: "fixture-sensitive-note"}
	item, err := d.CreateCapturedCredential(ctx, first.ID, input)
	if err != nil || item.ID == 0 || item.TaskID != first.ID || item.UsernameMasked != "••••••" || !item.HasSecret || !item.HasNote || item.Verified {
		t.Fatal("create metadata", item, err)
	}
	var cipher string
	if err := d.QueryRow(`SELECT secret FROM credential_inventory WHERE id=$1`, item.ID).Scan(&cipher); err != nil || !isEncrypted(cipher) {
		t.Fatal("inventory payload was not sealed", err)
	}
	for _, canary := range []string{input.Username, strings.TrimSpace(input.Secret), input.Note} {
		if strings.Contains(cipher, canary) {
			t.Fatalf("ciphertext exposed a sensitive fixture value %q", canary)
		}
	}
	page, err := d.ListCapturedCredentials(ctx, first.ID, 25, 0)
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatal(page, err)
	}
	raw, _ := json.Marshal(page)
	for _, canary := range []string{input.Username, strings.TrimSpace(input.Secret), input.Note, "enc:v1:", `"secret":`, `"note":`, `"username":`} {
		if strings.Contains(string(raw), canary) {
			t.Fatalf("list exposed %q: %s", canary, raw)
		}
	}
	if _, err := d.CapturedCredential(ctx, second.ID, item.ID); !errors.Is(err, ErrCapturedCredentialNotFound) {
		t.Fatal("cross-task get", err)
	}
	newNote := "replacement encrypted fixture note"
	if _, err := d.UpdateCapturedCredential(ctx, second.ID, item.ID, CapturedCredentialPatch{Note: &newNote}); !errors.Is(err, ErrCapturedCredentialNotFound) {
		t.Fatal("cross-task update", err)
	}
	if _, err := d.SetCapturedCredentialVerified(ctx, second.ID, item.ID, true); !errors.Is(err, ErrCapturedCredentialNotFound) {
		t.Fatal("cross-task verification", err)
	}
	if err := d.DeleteCapturedCredential(ctx, second.ID, item.ID); !errors.Is(err, ErrCapturedCredentialNotFound) {
		t.Fatal("cross-task delete", err)
	}
	verified, err := d.SetCapturedCredentialVerified(ctx, first.ID, item.ID, true)
	if err != nil || !verified.Verified || verified.VerifiedAt == nil {
		t.Fatal("manual verification", verified, err)
	}
	updated, err := d.UpdateCapturedCredential(ctx, first.ID, item.ID, CapturedCredentialPatch{Note: &newNote})
	if err != nil || updated.Verified || updated.VerifiedAt != nil {
		t.Fatal("edit did not invalidate manual verification", updated, err)
	}
	if err := d.QueryRow(`SELECT secret FROM credential_inventory WHERE id=$1`, item.ID).Scan(&cipher); err != nil {
		t.Fatal(err)
	}
	plain, err := openSecret(colCapturedCredentialSecret, cipher)
	var payload capturedCredentialPayload
	if err != nil || json.Unmarshal([]byte(plain), &payload) != nil || payload.Secret != input.Secret || payload.Username != input.Username || payload.Note != newNote {
		t.Fatal("partial update did not preserve encrypted fields", err)
	}
	accounts, err := d.TaskCredentials(first.ID)
	if err != nil || len(accounts) != 0 {
		t.Fatal("inventory was copied into task test accounts", err)
	}
	if err := d.DeleteCapturedCredential(ctx, first.ID, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CapturedCredential(ctx, first.ID, item.ID); !errors.Is(err, ErrCapturedCredentialNotFound) {
		t.Fatal("deleted inventory item remained readable", err)
	}
}

func TestCapturedCredentialProvenanceAndLifecycleFence(t *testing.T) {
	d, first, second := capturedCredentialFixture(t)
	ctx := context.Background()
	assetID, err := d.Assets().UpsertRootDomain(UpsertRootDomainReq{Domain: fmt.Sprintf("inventory-%d.fixture.invalid", first.ID), TaskID: first.ID})
	if err != nil {
		t.Fatal(err)
	}
	intentID, err := d.Exploration(first.ExplorationID).AddIntent(map[string]any{"summary": "recorded evidence fixture"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	var sessionID int64
	if err := d.QueryRow(`INSERT INTO sessions(kind,created_by_task) VALUES('http_php',$1) RETURNING id`, first.ID).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM sessions WHERE id=$1`, sessionID) })
	in := CapturedCredentialInput{Kind: "token", Secret: "fixture-token", SourceHostAssetID: assetID, SourceIntentID: intentID, SourceSessionID: sessionID}
	if _, err := d.CreateCapturedCredential(ctx, second.ID, in); !errors.Is(err, ErrCapturedCredentialInvalid) {
		t.Fatal("foreign source lineage accepted", err)
	}
	item, err := d.CreateCapturedCredential(ctx, first.ID, in)
	if err != nil || item.SourceHostAssetID == nil || *item.SourceHostAssetID != assetID || item.SourceIntentID == nil || *item.SourceIntentID != intentID || item.SourceSessionID == nil || *item.SourceSessionID != sessionID {
		t.Fatal("lineage was not retained", item, err)
	}
	if _, err := d.CapturedCredentialPlanCandidates(ctx, second.ID, CredentialSuggestionTarget{AssetID: assetID}); !errors.Is(err, ErrCapturedCredentialInvalid) {
		t.Fatal("suggestion target accepted another task's asset", err)
	}
	if _, err := d.Exec(`UPDATE tasks SET archived_at=now() WHERE id=$1`, first.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`UPDATE tasks SET archived_at=NULL WHERE id=$1`, first.ID) })
	if _, err := d.ListCapturedCredentials(ctx, first.ID, 25, 0); !errors.Is(err, ErrCapturedCredentialUnavailable) {
		t.Fatal("archived inventory remained readable", err)
	}
	if err := d.DeleteCapturedCredential(ctx, first.ID, item.ID); !errors.Is(err, ErrCapturedCredentialUnavailable) {
		t.Fatal("archived inventory remained mutable", err)
	}
}

func TestCapturedCredentialListsDoNotDecryptDamagedPayloads(t *testing.T) {
	d, task, _ := capturedCredentialFixture(t)
	ctx := context.Background()
	item, err := d.CreateCapturedCredential(ctx, task.ID, CapturedCredentialInput{Kind: "token", Domain: "fixture.invalid", Secret: "fixture-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE credential_inventory SET secret='enc:v1:malformed' WHERE id=$1`, item.ID); err != nil {
		t.Fatal(err)
	}
	page, err := d.ListCapturedCredentials(ctx, task.ID, 25, 0)
	if err != nil || len(page.Items) != 1 {
		t.Fatal("metadata list attempted to decrypt the secret", err)
	}
	note := "fixture note"
	if _, err := d.UpdateCapturedCredential(ctx, task.ID, item.ID, CapturedCredentialPatch{Note: &note}); err == nil {
		t.Fatal("an edit silently replaced an undecryptable secret")
	}
}
