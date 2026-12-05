package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/hexsen929/openai/kb"
)

var ErrKBShareLimit = errors.New("at most 128 active knowledge share tokens")

type KBImportReport struct {
	Imported       int             `json:"imported"`
	Existing       int             `json:"existing_count"`
	Invalid        int             `json:"invalid"`
	MissingContent int             `json:"missing_content"`
	DryRun         bool            `json:"dry_run"`
	Errors         []KBImportIssue `json:"errors"`
}
type KBImportIssue struct {
	Index int    `json:"index"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

// KBImportBatch validates each item independently. Bad source records never roll
// back good ones. SQL/connection errors still abort the request and are not
// misrepresented as malformed material. Same-code human edits are immutable here.
func (d *DB) KBImportBatch(ctx context.Context, entries []kb.Entry, dry bool) (KBImportReport, error) {
	out := KBImportReport{DryRun: dry, Errors: []KBImportIssue{}}
	if len(entries) > 10000 {
		return out, fmt.Errorf("at most 10000 entries per batch")
	}
	seen := map[string]bool{}
	for i, e := range entries {
		if e.SourceFindingID != 0 {
			e.OriginFindingID = e.SourceFindingID
		}
		e.ID = 0
		e.SourceFindingID = 0
		e.SourceEvidenceVersion = 0
		if err := e.Validate(); err != nil {
			out.Invalid++
			if len(out.Errors) < 100 {
				out.Errors = append(out.Errors, KBImportIssue{i, e.Code, err.Error()})
			}
			continue
		}
		if strings.TrimSpace(e.Content) == "" {
			out.MissingContent++
		}
		var exists bool
		if err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb_entries WHERE code=$1)`, e.Code).Scan(&exists); err != nil {
			return out, err
		}
		if exists || seen[e.Code] {
			out.Existing++
			continue
		}
		seen[e.Code] = true
		if dry {
			out.Imported++
			continue
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return out, err
		}
		res, err := d.ExecContext(ctx, `INSERT INTO kb_entries(code,body,polarity,hit_count,used_on) VALUES($1,$2::jsonb,$3,$4,$5) ON CONFLICT(code) DO NOTHING`, e.Code, raw, e.Polarity, max(e.HitCount, 0), e.UsedOn)
		if err != nil {
			return out, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return out, err
		}
		if n == 1 {
			out.Imported++
		} else {
			out.Existing++
		}
	}
	return out, nil
}

// KBExportTo is a bounded, portable backup, including local attribution and
// usage history. Public exchange must use KBExportShareTo instead. Live finding
// identities cannot be restored into another instance and become origin hints.
func (d *DB) KBExportTo(ctx context.Context, w io.Writer, content bool) error {
	return d.kbExportTo(ctx, w, content, false)
}

// KBExportShareTo uses a dedicated allowlist and cannot expose local project,
// asset, finding or usage metadata even when a share-token caller adds options.
func (d *DB) KBExportShareTo(ctx context.Context, w io.Writer, content bool) error {
	return d.kbExportTo(ctx, w, content, true)
}

func (d *DB) kbExportTo(ctx context.Context, w io.Writer, content, share bool) error {
	rows, err := d.QueryContext(ctx, `SELECT code,body,polarity,hit_count,used_on FROM kb_entries WHERE `+kbCurrentSourceSQL+` ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if _, err = io.WriteString(w, `{"format":"openai-kb-v1","entries":[`); err != nil {
		return err
	}
	first := true
	enc := json.NewEncoder(w)
	for rows.Next() {
		var code, p, u string
		var raw []byte
		var hit int64
		if err = rows.Scan(&code, &raw, &p, &hit, &u); err != nil {
			return err
		}
		var e kb.Entry
		if err = json.Unmarshal(raw, &e); err != nil {
			return err
		}
		e.Code = code
		e.Polarity = p
		e.HitCount = hit
		e.UsedOn = u
		var encoded any
		if share {
			encoded = kb.ShareProjection(e, content)
		}
		e.ID = 0
		if e.SourceFindingID != 0 {
			e.OriginFindingID = e.SourceFindingID
		}
		e.SourceFindingID = 0
		e.SourceEvidenceVersion = 0
		e.HasContent = strings.TrimSpace(e.Content) != ""
		if !content {
			e.Content = ""
		}
		e.Path = ""
		if !first {
			if _, err = io.WriteString(w, ","); err != nil {
				return err
			}
		}
		first = false
		if !share {
			encoded = e
		}
		if err = enc.Encode(encoded); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	_, err = io.WriteString(w, "]}\n")
	return err
}

type KBShareToken struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Revoked   bool      `json:"revoked"`
}

func tokenDigest(token string) string {
	v := sha256.Sum256([]byte(token))
	return hex.EncodeToString(v[:])
}
func (d *DB) KBCreateShare(ctx context.Context, name string, ttl time.Duration) (KBShareToken, string, error) {
	var v KBShareToken
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 || ttl < time.Minute || ttl > 24*time.Hour {
		return v, "", fmt.Errorf("name and TTL of 1–1440 minutes required")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return v, "", err
	}
	token := "kb_" + base64.RawURLEncoding.EncodeToString(b)
	v.ID = tokenDigest(token)[:24]
	v.Name = name
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return v, "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(7337741061)`); err != nil {
		return v, "", err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM kb_share_tokens WHERE revoked OR expires_at<=now()`); err != nil {
		return v, "", err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM kb_share_tokens`).Scan(&count); err != nil {
		return v, "", err
	}
	if count >= 128 {
		return v, "", ErrKBShareLimit
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO kb_share_tokens(id,name,digest,expires_at) VALUES($1,$2,$3,now()+($4 * interval '1 second')) RETURNING created_at,expires_at`, v.ID, name, tokenDigest(token), int64(ttl.Seconds())).Scan(&v.CreatedAt, &v.ExpiresAt)
	if err != nil {
		return v, "", err
	}
	if err = tx.Commit(); err != nil {
		return v, "", err
	}
	return v, token, nil
}
func (d *DB) KBShareValid(ctx context.Context, token string) bool {
	if len(token) != 46 || !strings.HasPrefix(token, "kb_") {
		return false
	}
	var ok bool
	err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM kb_share_tokens WHERE digest=$1 AND NOT revoked AND expires_at>now())`, tokenDigest(token)).Scan(&ok)
	return err == nil && ok
}
func (d *DB) KBListShares(ctx context.Context) ([]KBShareToken, error) {
	rows, err := d.QueryContext(ctx, `SELECT id,name,created_at,expires_at,revoked FROM kb_share_tokens ORDER BY created_at DESC LIMIT 128`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KBShareToken{}
	for rows.Next() {
		var v KBShareToken
		if err = rows.Scan(&v.ID, &v.Name, &v.CreatedAt, &v.ExpiresAt, &v.Revoked); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (d *DB) KBRevokeShare(ctx context.Context, id string, remove bool) error {
	query := `UPDATE kb_share_tokens SET revoked=true WHERE id=$1`
	if remove {
		query = `DELETE FROM kb_share_tokens WHERE id=$1`
	}
	res, err := d.ExecContext(ctx, query, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}
