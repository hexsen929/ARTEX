package db

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hexsen929/openai/docrefs"
)

func mustReferenceCipher(t *testing.T, key string) string {
	t.Helper()
	value, err := sealSecret(colReferenceKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return value
}
func TestReferenceConfigUsesNativeSecretStorageAndDestinationAffinity(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	old, err := d.ReferenceConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(`UPDATE reference_config SET enabled=$1,base_url=$2,model=$3,dimension=$4,api_key=$5,epoch=$6`, old.Enabled, old.BaseURL, old.Model, old.Dimension, mustReferenceCipher(t, old.APIKey), old.Epoch)
	})
	c := old
	c.BaseURL = "https://embedding.example.test/v1"
	c.Model = "fixture"
	c.Dimension = 2
	key := "synthetic-reference-credential"
	c, err = d.SaveReferenceConfig(t.Context(), c, &key)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = d.QueryRow(`SELECT api_key FROM reference_config WHERE singleton`).Scan(&stored); err != nil || !strings.HasPrefix(stored, secretPrefix) || strings.Contains(stored, key) {
		t.Fatal("key was not sealed", err)
	}
	raw, _ := json.Marshal(c)
	if strings.Contains(string(raw), key) || strings.Contains(string(raw), "api_key") {
		t.Fatal("configuration leaked key")
	}
	moved := c
	moved.BaseURL = "https://other.example.test/v1"
	if _, err = d.SaveReferenceConfig(t.Context(), moved, nil); !errors.Is(err, docrefs.ErrInput) {
		t.Fatal("key silently moved", err)
	}
	if _, err = d.SaveReferenceConfig(t.Context(), old, nil); !errors.Is(err, docrefs.ErrConflict) {
		t.Fatal("stale epoch accepted", err)
	}
}
func TestReferenceArchiveRoundTripAndQueuedWriteFence(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	task, err := d.CreateTask("reference archive fixture", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = d.Exec(`DELETE FROM task_archives WHERE task_id=$1`, task.ID)
		_ = d.DeleteTask(task.ID)
	}()
	global, err := d.SaveReferenceDocument(t.Context(), docrefs.Document{Title: "global archive control", Content: "global fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM reference_docs WHERE id=$1`, global.ID)
	doc, err := d.SaveReferenceDocument(t.Context(), docrefs.Document{TaskID: task.ID, Title: "task archive fixture", Content: "reference archive fixture evidence"})
	if err != nil {
		t.Fatal(err)
	}
	gap, err := d.SaveReferenceDocument(t.Context(), docrefs.Document{Title: "reference sequence gap fixture", Content: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`DELETE FROM reference_docs WHERE id=$1`, gap.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`UPDATE tasks SET status='paused',paused=true WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	archive, err := d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.SaveReferenceDocument(t.Context(), *doc); err == nil {
		t.Fatal("queued archive accepted a document edit")
	}
	if _, err = d.ReferenceDocumentForTask(t.Context(), global.ID, task.ID); err == nil {
		t.Fatal("queued task read global document")
	}
	if _, err = d.Exec(`UPDATE task_archives SET state=$2 WHERE id=$1`, archive.ID, Archiving); err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.SnapshotTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.FormatVersion != TaskArchiveFormatVersion || snapshot.DataCounts["reference_docs"] != 1 {
		t.Fatal("reference snapshot incomplete", snapshot.DataCounts)
	}
	if err = d.CompleteTaskArchive(archive.ID, snapshot, "synthetic.archive", "synthetic-checksum", 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = d.ReferenceDocument(t.Context(), doc.ID); err == nil {
		t.Fatal("hot document was not compacted")
	}
	if _, err = d.Exec(`UPDATE task_archives SET state=$2 WHERE id=$1`, archive.ID, Restoring); err != nil {
		t.Fatal(err)
	}
	original := append(json.RawMessage(nil), snapshot.Tables["reference_docs"]...)
	var rows []map[string]any
	if err = json.Unmarshal(original, &rows); err != nil {
		t.Fatal(err)
	}
	rows[0]["task_id"] = 0
	bad, _ := json.Marshal(rows)
	snapshot.Tables["reference_docs"] = bad
	if _, err = d.RestoreTaskArchive(archive.ID, snapshot, 0); err == nil {
		t.Fatal("cross-scope document restored")
	}
	if got, err := d.ReferenceDocument(t.Context(), global.ID); err != nil || got.Content != "global fixture" {
		t.Fatal("global control changed", got, err)
	}
	snapshot.Tables["reference_docs"] = original
	if _, err = d.RestoreTaskArchive(archive.ID, snapshot, 0); err != nil {
		t.Fatal(err)
	}
	if _, readErr := d.ReferenceDocumentForTask(t.Context(), doc.ID, task.ID); readErr == nil {
		t.Fatal("restoring task read references before native restore completed")
	}
	if err = d.CompleteTaskArchiveRestore(archive.ID); err != nil {
		t.Fatal(err)
	}
	restored, err := d.ReferenceDocumentForTask(t.Context(), doc.ID, task.ID)
	if err != nil || restored.Content != doc.Content || restored.Indexed {
		t.Fatal(restored, err)
	}
	next, err := d.SaveReferenceDocument(t.Context(), docrefs.Document{Title: "reference sequence after restore", Content: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM reference_docs WHERE id=$1`, next.ID)
	if next.ID <= gap.ID {
		t.Fatalf("archive restore rewound document identities: next=%d, prior=%d", next.ID, gap.ID)
	}
	chunks, err := d.ReferenceChunks(t.Context(), doc.ID)
	if err != nil || len(chunks) != doc.Chunks {
		t.Fatal("chunks not rebuilt", chunks, err)
	}
}
