package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

var colCapturedCredentialSecret = secretColumn{"credential_inventory", "secret", false, ""}

var (
	ErrCapturedCredentialInvalid     = errors.New("invalid credential inventory input")
	ErrCapturedCredentialNotFound    = errors.New("credential inventory entry not found")
	ErrCapturedCredentialUnavailable = errors.New("credential inventory task is unavailable")
)

// CapturedCredential is a metadata-only projection. No read/list/plan method
// selects the encrypted payload, username or note. This is deliberately not a
// TaskCredential: inventory entries never become test accounts or agent inputs.
type CapturedCredential struct {
	ID                int64      `json:"id"`
	TaskID            int64      `json:"task_id"`
	Kind              string     `json:"kind"`
	Domain            string     `json:"domain"`
	UsernameMasked    string     `json:"username_masked"`
	HasSecret         bool       `json:"has_secret"`
	HasNote           bool       `json:"has_note"`
	Source            string     `json:"source"`
	SourceTaskID      int64      `json:"source_task_id"`
	SourceHostAssetID *int64     `json:"source_host_asset_id,omitempty"`
	SourceIntentID    *int64     `json:"source_intent_id,omitempty"`
	SourceSessionID   *int64     `json:"source_session_id,omitempty"`
	Verified          bool       `json:"verified"`
	VerifiedAt        *time.Time `json:"verified_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type CapturedCredentialInput struct {
	Kind              string `json:"kind"`
	Domain            string `json:"domain"`
	Username          string `json:"username"`
	Secret            string `json:"secret"`
	Note              string `json:"note"`
	Source            string `json:"source"`
	SourceTaskID      int64  `json:"source_task_id"`
	SourceHostAssetID int64  `json:"source_host_asset_id"`
	SourceIntentID    int64  `json:"source_intent_id"`
	SourceSessionID   int64  `json:"source_session_id"`
}

// A nil sensitive field preserves its current encrypted value. An explicit
// empty username/note clears it; an empty secret is always rejected.
type CapturedCredentialPatch struct {
	Kind     *string `json:"kind,omitempty"`
	Domain   *string `json:"domain,omitempty"`
	Username *string `json:"username,omitempty"`
	Secret   *string `json:"secret,omitempty"`
	Note     *string `json:"note,omitempty"`
}

type CapturedCredentialPage struct {
	Items  []CapturedCredential `json:"items"`
	Total  int                  `json:"total"`
	Limit  int                  `json:"limit"`
	Offset int                  `json:"offset"`
}

type capturedCredentialPayload struct {
	Username string `json:"username"`
	Secret   string `json:"secret"`
	Note     string `json:"note"`
}

// NormalizeCredentialDomain only canonicalizes an explicit host/realm label;
// it performs no DNS lookup and never accepts a URL carrying access values.
func NormalizeCredentialDomain(raw string) (string, error) {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if domain == "" {
		return "", nil
	}
	if ip := net.ParseIP(domain); ip != nil {
		return ip.String(), nil
	}
	if len(domain) > 253 || strings.HasPrefix(domain, ".") || strings.Contains(domain, "..") {
		return "", fmt.Errorf("%w: domain must be a host or realm label", ErrCapturedCredentialInvalid)
	}
	for _, ch := range domain {
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '-' || ch == '_') {
			return "", fmt.Errorf("%w: domain must be a host or realm label", ErrCapturedCredentialInvalid)
		}
	}
	return domain, nil
}

func validCapturedCredentialKind(kind string) bool {
	switch kind {
	case "password", "hash", "token", "api_key", "certificate", "ssh_key", "other":
		return true
	}
	return false
}

func (in CapturedCredentialInput) normalized(taskID int64) (CapturedCredentialInput, error) {
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.Source = strings.ToLower(strings.TrimSpace(in.Source))
	if in.Source == "" {
		in.Source = "manual"
	}
	if in.SourceTaskID == 0 {
		in.SourceTaskID = taskID
	}
	var err error
	in.Domain, err = NormalizeCredentialDomain(in.Domain)
	if err != nil {
		return in, err
	}
	if taskID <= 0 || in.SourceTaskID != taskID || !validCapturedCredentialKind(in.Kind) || (in.Source != "manual" && in.Source != "import") {
		return in, fmt.Errorf("%w: task, kind or source is invalid", ErrCapturedCredentialInvalid)
	}
	if in.SourceHostAssetID < 0 || in.SourceIntentID < 0 || in.SourceSessionID < 0 || (in.Domain == "" && in.SourceHostAssetID == 0) {
		return in, fmt.Errorf("%w: provide a domain or source asset with positive lineage IDs", ErrCapturedCredentialInvalid)
	}
	if len(in.Secret) == 0 || len(in.Secret) > 128<<10 || len(in.Username) > 1024 || len(in.Note) > 16<<10 {
		return in, fmt.Errorf("%w: secret is required; one or more fields exceed their limits", ErrCapturedCredentialInvalid)
	}
	if !utf8.ValidString(in.Username) || !utf8.ValidString(in.Secret) || !utf8.ValidString(in.Note) {
		return in, fmt.Errorf("%w: sensitive fields must be valid UTF-8", ErrCapturedCredentialInvalid)
	}
	return in, nil
}

// Holding the task row prevents its archive/delete transaction from passing
// its final check until this operation commits. The separate state read runs
// after acquiring the lock, so a queued archive cannot hide in an old snapshot.
func (d *DB) beginCapturedCredentialTask(ctx context.Context, taskID int64) (*sql.Tx, error) {
	if taskID <= 0 {
		return nil, fmt.Errorf("%w: task_id must be positive", ErrCapturedCredentialInvalid)
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR SHARE`, taskID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrCapturedCredentialUnavailable
	}
	if err == nil {
		var blocked bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_archives WHERE task_id=$1 AND state IN ('archive_queued','archiving','restore_queued','restoring','delete_queued','deleting'))`, taskID).Scan(&blocked)
		if err == nil && blocked {
			err = ErrCapturedCredentialUnavailable
		}
	}
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func checkCapturedCredentialLineage(ctx context.Context, tx *sql.Tx, taskID int64, in CapturedCredentialInput) error {
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT
($2::bigint=0 OR EXISTS(SELECT 1 FROM task_asset_links WHERE task_id=$1 AND asset_id=$2))
AND ($3::bigint=0 OR EXISTS(SELECT 1 FROM exploration_nodes n JOIN tasks t ON t.exploration_id=n.exploration_id WHERE t.id=$1 AND n.id=$3 AND n.kind='intent' AND n.state<>'deleted'))
AND ($4::bigint=0 OR EXISTS(SELECT 1 FROM sessions s WHERE s.id=$4 AND (s.created_by_task=$1 OR EXISTS(SELECT 1 FROM task_session_bindings b WHERE b.task_id=$1 AND b.session_id=s.id))))`,
		taskID, in.SourceHostAssetID, in.SourceIntentID, in.SourceSessionID).Scan(&allowed)
	if err == nil && !allowed {
		return fmt.Errorf("%w: provenance does not belong to this task", ErrCapturedCredentialInvalid)
	}
	return err
}

const capturedCredentialColumns = `c.id,c.task_id,c.kind,c.domain,c.username_present,c.note_present,c.source,c.source_task_id,c.source_host_asset_id,c.source_intent_id,c.source_session_id,c.verified,c.verified_at,c.created_at,c.updated_at`

func scanCapturedCredential(row interface{ Scan(...any) error }) (CapturedCredential, error) {
	var out CapturedCredential
	var usernamePresent bool
	err := row.Scan(&out.ID, &out.TaskID, &out.Kind, &out.Domain, &usernamePresent, &out.HasNote, &out.Source, &out.SourceTaskID, &out.SourceHostAssetID, &out.SourceIntentID, &out.SourceSessionID, &out.Verified, &out.VerifiedAt, &out.CreatedAt, &out.UpdatedAt)
	if usernamePresent {
		out.UsernameMasked = "••••••"
	}
	out.HasSecret = true
	return out, err
}

func capturedCredentialMetadata(ctx context.Context, tx *sql.Tx, taskID, id int64) (CapturedCredential, error) {
	out, err := scanCapturedCredential(tx.QueryRowContext(ctx, `SELECT `+capturedCredentialColumns+` FROM credential_inventory c WHERE c.task_id=$1 AND c.id=$2`, taskID, id))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrCapturedCredentialNotFound
	}
	return out, err
}

func (d *DB) CreateCapturedCredential(ctx context.Context, taskID int64, in CapturedCredentialInput) (CapturedCredential, error) {
	in, err := in.normalized(taskID)
	if err != nil {
		return CapturedCredential{}, err
	}
	payload, err := json.Marshal(capturedCredentialPayload{Username: in.Username, Secret: in.Secret, Note: in.Note})
	if err != nil {
		return CapturedCredential{}, err
	}
	sealed, err := sealSecret(colCapturedCredentialSecret, string(payload))
	if err != nil {
		return CapturedCredential{}, err
	}
	tx, err := d.beginCapturedCredentialTask(ctx, taskID)
	if err != nil {
		return CapturedCredential{}, err
	}
	defer tx.Rollback()
	if err := checkCapturedCredentialLineage(ctx, tx, taskID, in); err != nil {
		return CapturedCredential{}, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO credential_inventory(task_id,kind,domain,secret,username_present,note_present,source,source_task_id,source_host_asset_id,source_intent_id,source_session_id)
VALUES($1,$2,$3,$4,$5,$6,$7,$1,NULLIF($8::bigint,0),NULLIF($9::bigint,0),NULLIF($10::bigint,0)) RETURNING id`, taskID, in.Kind, in.Domain, sealed, in.Username != "", in.Note != "", in.Source, in.SourceHostAssetID, in.SourceIntentID, in.SourceSessionID).Scan(&id)
	if err != nil {
		return CapturedCredential{}, err
	}
	out, err := capturedCredentialMetadata(ctx, tx, taskID, id)
	if err != nil {
		return CapturedCredential{}, err
	}
	return out, tx.Commit()
}

func (d *DB) CapturedCredential(ctx context.Context, taskID, id int64) (CapturedCredential, error) {
	tx, err := d.beginCapturedCredentialTask(ctx, taskID)
	if err != nil {
		return CapturedCredential{}, err
	}
	defer tx.Rollback()
	out, err := capturedCredentialMetadata(ctx, tx, taskID, id)
	if err != nil {
		return CapturedCredential{}, err
	}
	return out, tx.Commit()
}

func (d *DB) ListCapturedCredentials(ctx context.Context, taskID int64, limit, offset int) (CapturedCredentialPage, error) {
	return d.listCapturedCredentials(ctx, taskID, limit, offset, nil)
}

func (d *DB) listCapturedCredentials(ctx context.Context, taskID int64, limit, offset int, target *CredentialSuggestionTarget) (CapturedCredentialPage, error) {
	if limit < 1 || limit > 500 || offset < 0 {
		return CapturedCredentialPage{}, fmt.Errorf("%w: limit must be 1..500 and offset nonnegative", ErrCapturedCredentialInvalid)
	}
	tx, err := d.beginCapturedCredentialTask(ctx, taskID)
	if err != nil {
		return CapturedCredentialPage{}, err
	}
	defer tx.Rollback()
	page := CapturedCredentialPage{Items: []CapturedCredential{}, Limit: limit, Offset: offset}
	domain, assetID := "", int64(0)
	if target != nil {
		domain, assetID = target.Domain, target.AssetID
		if assetID > 0 {
			if err := checkCapturedCredentialLineage(ctx, tx, taskID, CapturedCredentialInput{SourceHostAssetID: assetID}); err != nil {
				return page, err
			}
		}
	}
	where := ` FROM credential_inventory c WHERE c.task_id=$1 AND (NOT $2::boolean OR ($3::text<>'' AND c.domain=$3) OR ($4::bigint>0 AND c.source_host_asset_id=$4))`
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+where, taskID, target != nil, domain, assetID).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+capturedCredentialColumns+where+` ORDER BY c.id DESC LIMIT $5 OFFSET $6`, taskID, target != nil, domain, assetID, limit, offset)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		item, err := scanCapturedCredential(rows)
		if err != nil {
			rows.Close()
			return page, err
		}
		page.Items = append(page.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func (d *DB) UpdateCapturedCredential(ctx context.Context, taskID, id int64, patch CapturedCredentialPatch) (CapturedCredential, error) {
	if patch.Kind == nil && patch.Domain == nil && patch.Username == nil && patch.Secret == nil && patch.Note == nil {
		return CapturedCredential{}, fmt.Errorf("%w: provide at least one change", ErrCapturedCredentialInvalid)
	}
	tx, err := d.beginCapturedCredentialTask(ctx, taskID)
	if err != nil {
		return CapturedCredential{}, err
	}
	defer tx.Rollback()
	var kind, domain, sealed string
	var assetID sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT kind,domain,secret,source_host_asset_id FROM credential_inventory WHERE task_id=$1 AND id=$2 FOR UPDATE`, taskID, id).Scan(&kind, &domain, &sealed, &assetID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrCapturedCredentialNotFound
	}
	if err != nil {
		return CapturedCredential{}, err
	}
	plain, err := openSecret(colCapturedCredentialSecret, sealed)
	if err != nil {
		return CapturedCredential{}, err
	}
	var payload capturedCredentialPayload
	if err := json.Unmarshal([]byte(plain), &payload); err != nil {
		return CapturedCredential{}, errors.New("credential inventory payload is invalid")
	}
	for _, update := range []struct{ dst, src *string }{{&kind, patch.Kind}, {&domain, patch.Domain}, {&payload.Username, patch.Username}, {&payload.Secret, patch.Secret}, {&payload.Note, patch.Note}} {
		if update.src != nil {
			*update.dst = *update.src
		}
	}
	input, err := (CapturedCredentialInput{Kind: kind, Domain: domain, Username: payload.Username, Secret: payload.Secret, Note: payload.Note, SourceHostAssetID: assetID.Int64}).normalized(taskID)
	if err != nil {
		return CapturedCredential{}, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return CapturedCredential{}, err
	}
	sealed, err = sealSecret(colCapturedCredentialSecret, string(raw))
	if err != nil {
		return CapturedCredential{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE credential_inventory SET kind=$3,domain=$4,secret=$5,username_present=$6,note_present=$7,verified=false,verified_at=NULL,updated_at=now() WHERE task_id=$1 AND id=$2`, taskID, id, input.Kind, input.Domain, sealed, payload.Username != "", payload.Note != "")
	if err != nil {
		return CapturedCredential{}, err
	}
	out, err := capturedCredentialMetadata(ctx, tx, taskID, id)
	if err != nil {
		return CapturedCredential{}, err
	}
	return out, tx.Commit()
}

func (d *DB) SetCapturedCredentialVerified(ctx context.Context, taskID, id int64, verified bool) (CapturedCredential, error) {
	tx, err := d.beginCapturedCredentialTask(ctx, taskID)
	if err != nil {
		return CapturedCredential{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE credential_inventory SET verified=$3,verified_at=CASE WHEN $3 THEN now() ELSE NULL END,updated_at=now() WHERE task_id=$1 AND id=$2`, taskID, id, verified)
	if err != nil {
		return CapturedCredential{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return CapturedCredential{}, err
		}
		return CapturedCredential{}, ErrCapturedCredentialNotFound
	}
	out, err := capturedCredentialMetadata(ctx, tx, taskID, id)
	if err != nil {
		return CapturedCredential{}, err
	}
	return out, tx.Commit()
}

func (d *DB) DeleteCapturedCredential(ctx context.Context, taskID, id int64) error {
	tx, err := d.beginCapturedCredentialTask(ctx, taskID)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM credential_inventory WHERE task_id=$1 AND id=$2`, taskID, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return ErrCapturedCredentialNotFound
	}
	return tx.Commit()
}

type CredentialSuggestionTarget struct {
	Domain  string `json:"domain"`
	AssetID int64  `json:"asset_id"`
}

func (target CredentialSuggestionTarget) Normalize() (CredentialSuggestionTarget, error) {
	var err error
	target.Domain, err = NormalizeCredentialDomain(target.Domain)
	if err != nil {
		return target, err
	}
	if target.AssetID < 0 || (target.AssetID == 0 && target.Domain == "") {
		return target, fmt.Errorf("%w: provide an explicit domain or asset", ErrCapturedCredentialInvalid)
	}
	return target, nil
}

type CredentialReuseSuggestion struct {
	CredentialID int64    `json:"credential_id"`
	TaskID       int64    `json:"task_id"`
	Score        int      `json:"score"`
	Reasons      []string `json:"reasons"`
	Verified     bool     `json:"verified"`
}

// CredentialReuseSuggestions is metadata-only and deterministic. It never
// infers parent domains, selects a secret, connects to a host or attempts login.
func CredentialReuseSuggestions(taskID int64, target CredentialSuggestionTarget, items []CapturedCredential) ([]CredentialReuseSuggestion, error) {
	target, err := target.Normalize()
	if err != nil || taskID <= 0 {
		if err == nil {
			err = fmt.Errorf("%w: task_id must be positive", ErrCapturedCredentialInvalid)
		}
		return nil, err
	}
	out := []CredentialReuseSuggestion{}
	for _, item := range items {
		if item.TaskID != taskID {
			continue
		}
		suggestion := CredentialReuseSuggestion{CredentialID: item.ID, TaskID: taskID, Verified: item.Verified, Reasons: []string{}}
		if target.Domain != "" && item.Domain == target.Domain {
			suggestion.Score = 60
			suggestion.Reasons = append(suggestion.Reasons, "exact_explicit_domain")
		}
		if target.AssetID > 0 && item.SourceHostAssetID != nil && *item.SourceHostAssetID == target.AssetID {
			if suggestion.Score > 0 {
				suggestion.Score = 95
			} else {
				suggestion.Score = 80
			}
			suggestion.Reasons = append(suggestion.Reasons, "exact_explicit_source_asset")
		}
		if suggestion.Score == 0 {
			continue
		}
		if item.Verified {
			suggestion.Score += 5
			suggestion.Reasons = append(suggestion.Reasons, "operator_marked_verified")
		}
		out = append(out, suggestion)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].CredentialID < out[j].CredentialID
	})
	return out, nil
}

func (d *DB) CapturedCredentialPlanCandidates(ctx context.Context, taskID int64, target CredentialSuggestionTarget) (CapturedCredentialPage, error) {
	target, err := target.Normalize()
	if err != nil {
		return CapturedCredentialPage{}, err
	}
	return d.listCapturedCredentials(ctx, taskID, 500, 0, &target)
}
