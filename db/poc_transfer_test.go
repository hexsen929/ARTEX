package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/kb"
)

func TestKBImportBatchContinuesPastInvalidAndPreservesExisting(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	existing := kb.Entry{Code: prefix + "-existing", Title: "local edit", Category: "protocol", Content: "local body"}
	if _, _, err := d.KBPut(ctx, existing); err != nil {
		t.Fatal(err)
	}
	entries := []kb.Entry{
		{Code: prefix + "-existing", Title: "import overwrite", Category: "protocol", Content: "imported body"},
		{Code: prefix + "-new", Title: "new reference", Category: "info-leak", Kind: "methodology", Polarity: "context"},
		{Code: prefix + "-bad", Title: "invalid", Category: "not-a-category"},
	}
	preview, err := d.KBImportBatch(ctx, entries, true)
	if err != nil || !preview.DryRun || preview.Imported != 1 || preview.Existing != 1 || preview.Invalid != 1 || preview.MissingContent != 1 || len(preview.Errors) != 1 {
		t.Fatal(preview, err)
	}
	if _, err = d.KBGet(ctx, prefix+"-new", false, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("dry run changed database", err)
	}
	result, err := d.KBImportBatch(ctx, entries, false)
	if err != nil || result.Imported != 1 || result.Existing != 1 || result.Invalid != 1 {
		t.Fatal(result, err)
	}
	got, err := d.KBGet(ctx, prefix+"-existing", false, "")
	if err != nil || got.Title != "local edit" || got.Content != "local body" {
		t.Fatal(got, err)
	}
	got, err = d.KBGet(ctx, prefix+"-new", false, "")
	if err != nil || got.HasContent {
		t.Fatal(got, err)
	}
}
func TestKBExportDropsLocalFindingIdentityAndCanOmitContent(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	finding, err := d.AddFinding(0, 0, "protocol", "fixture source", "low", "fixture summary", "fixture evidence", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM findings WHERE id=$1`, finding) })
	entry := kb.Entry{Code: prefix, Title: "fixture", Category: "protocol", Content: "local fixture body", SourceFindingID: finding, SourceEvidenceVersion: 42}
	if _, _, err := d.KBPut(ctx, entry); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := d.KBExportTo(ctx, &out, false); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Format  string     `json:"format"`
		Entries []kb.Entry `json:"entries"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Format != "openai-kb-v1" {
		t.Fatal(payload)
	}
	var got kb.Entry
	for _, candidate := range payload.Entries {
		if candidate.Code == prefix {
			got = candidate
		}
	}
	if got.Code != prefix || got.Content != "" || got.SourceFindingID != 0 || got.SourceEvidenceVersion != 0 || got.OriginFindingID != finding || !got.HasContent {
		t.Fatal(got)
	}
	if strings.Contains(out.String(), "local fixture body") {
		t.Fatal("metadata-only export leaked body")
	}
}
func TestKBShareTokensAreExpiringRevocableAndStoredAsDigest(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	share, token, err := d.KBCreateShare(ctx, prefix+" view", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM kb_share_tokens WHERE id=$1`, share.ID) })
	if !strings.HasPrefix(token, "kb_") || len(token) != 46 || share.ID == token || !d.KBShareValid(ctx, token) || d.KBShareValid(ctx, "kb_invalid") {
		t.Fatal(share, token)
	}
	var digest string
	if err = d.QueryRow(`SELECT digest FROM kb_share_tokens WHERE id=$1`, share.ID).Scan(&digest); err != nil || digest != tokenDigest(token) {
		t.Fatal(digest, err)
	}
	if err = d.KBRevokeShare(ctx, share.ID, false); err != nil || d.KBShareValid(ctx, token) {
		t.Fatal(err)
	}
	if err = d.KBRevokeShare(ctx, share.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = d.KBListShares(ctx); err != nil {
		t.Fatal(err)
	}
	_, _, err = d.KBCreateShare(ctx, fmt.Sprint(prefix, " bad"), time.Second)
	if err == nil {
		t.Fatal("accepted an expiry below one minute")
	}
}

func TestLegacyPOCBodyReadsStayInsideConfiguredTree(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	pocs := filepath.Join(dir, "pocs")
	if err := os.MkdirAll(filepath.Join(pocs, "fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	valid := filepath.Join(pocs, "fixture", "body.txt")
	if err := os.WriteFile(valid, []byte("bounded reference body"), 0600); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "private.txt")
	if err := os.WriteFile(secret, []byte("outside fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	path := portablePOCPath(dir, `C:\old-install\redteam\pocs\fixture\body.txt`)
	if body, err := legacyPOCContent(dir, path); err != nil || body != "bounded reference body" {
		t.Fatal(path, body, err)
	}
	if body, err := legacyPOCContent(dir, secret); err == nil || body != "" {
		t.Fatal("read an outside body", body, err)
	}
	if err := os.Symlink(outside, filepath.Join(pocs, "escape")); err != nil {
		t.Fatal(err)
	}
	if path := portablePOCPath(dir, "pocs/escape/private.txt"); path != "" {
		t.Fatal("followed escaping directory symlink", path)
	}
	if path := portablePOCPath(dir, "pocs/../../outside/private.txt"); path != "" {
		t.Fatal("accepted traversal", path)
	}
	other := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(other, "pocs")); err != nil {
		t.Fatal(err)
	}
	if path := portablePOCPath(other, "pocs/private.txt"); path != "" {
		t.Fatal("accepted symlinked resource root", path)
	}
}
