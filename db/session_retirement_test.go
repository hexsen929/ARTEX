package db

import (
	"encoding/json"
	"testing"
)

func TestRetireLegacyReverseSessionsIsIdempotentAndPreservesHistory(t *testing.T) {
	d, err := Open(scratchDSN(t, "legacy_reverse_retirement"))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	store := NewSessionStore(d, []byte("synthetic-reverse-retirement-key"))
	fixtures := []struct {
		kind, status, want string
		id                 int64
		ciphertext         string
	}{
		{kind: "reverse", status: SessionAlive, want: SessionDead},
		{kind: "reverse", status: SessionDead, want: SessionDead},
		{kind: "http_php", status: SessionAlive, want: SessionAlive},
	}
	for i := range fixtures {
		fixture := &fixtures[i]
		fixture.id, err = store.Create(t.Context(), &SessionRecord{Kind: fixture.kind, Status: fixture.status, URL: "fixture://unreachable", Secret: json.RawMessage(`{"fixture":"synthetic history"}`)})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.QueryRow(`SELECT secret FROM sessions WHERE id=$1`, fixture.id).Scan(&fixture.ciphertext); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := store.RetireLegacyReverseSessions(t.Context()); err != nil || count != 1 {
		t.Fatalf("retired=%d err=%v", count, err)
	}
	if count, err := store.RetireLegacyReverseSessions(t.Context()); err != nil || count != 0 {
		t.Fatalf("second retirement=%d err=%v", count, err)
	}
	for _, fixture := range fixtures {
		var status, ciphertext string
		if err := d.QueryRow(`SELECT status,secret FROM sessions WHERE id=$1`, fixture.id).Scan(&status, &ciphertext); err != nil {
			t.Fatal(err)
		}
		if status != fixture.want || ciphertext != fixture.ciphertext {
			t.Fatalf("history changed for %s: status=%s want=%s ciphertextChanged=%v", fixture.kind, status, fixture.want, ciphertext != fixture.ciphertext)
		}
	}
}
