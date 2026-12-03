package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"
)

var ErrReconScopeConflict = errors.New("scope suggestion already has a different decision")

// ReconScopeSuggestion records passive evidence. Approving it only updates the
// task's coverage scope; the independent target gate still requires its pins.
type ReconScopeSuggestion struct {
	ID              int64      `json:"id"`
	TaskID          int64      `json:"task_id"`
	SourceSessionID *int64     `json:"source_session_id,omitempty"`
	Network         string     `json:"network"`
	SampleIPs       []string   `json:"sample_ips"`
	Hits            int64      `json:"hits"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	LastSeen        time.Time  `json:"last_seen"`
	DecidedAt       *time.Time `json:"decided_at,omitempty"`
	DecidedBy       string     `json:"decided_by,omitempty"`
}

const reconScopeColumns = `id, task_id, source_session_id, network::text, sample_ips::text, hits, status, created_at, last_seen, decided_at, decided_by`

func scanReconScope(row interface{ Scan(...any) error }) (*ReconScopeSuggestion, error) {
	var v ReconScopeSuggestion
	var raw string
	if err := row.Scan(&v.ID, &v.TaskID, &v.SourceSessionID, &v.Network, &raw, &v.Hits, &v.Status, &v.CreatedAt, &v.LastSeen, &v.DecidedAt, &v.DecidedBy); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &v.SampleIPs); err != nil {
		return nil, err
	}
	return &v, nil
}

func normalizeReconSamples(network string, samples []string) (string, []string, error) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(network))
	if err != nil {
		return "", nil, fmt.Errorf("invalid network: %w", err)
	}
	prefix = prefix.Masked()
	// Passive aggregation has a fixed upper bound; an observation cannot propose
	// the whole Internet through a malformed default route.
	if (prefix.Addr().Is4() && prefix.Bits() < 24) || (!prefix.Addr().Is4() && prefix.Bits() < 48) {
		return "", nil, errors.New("recon suggestions must be /24 or narrower for IPv4, /48 or narrower for IPv6")
	}
	seen := map[string]bool{}
	for _, raw := range samples {
		ip, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || !prefix.Contains(ip) || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			continue
		}
		seen[ip.String()] = true
	}
	out := make([]string, 0, len(seen))
	for ip := range seen {
		out = append(out, ip)
	}
	sort.Strings(out)
	if len(out) > 16 {
		out = out[:16]
	}
	if len(out) == 0 {
		return "", nil, errors.New("at least one usable sample in the proposed network is required")
	}
	return prefix.String(), out, nil
}

func (d *DB) UpsertReconScopeSuggestion(ctx context.Context, taskID, sessionID int64, network string, samples []string) (bool, error) {
	network, samples, err := normalizeReconSamples(network, samples)
	if err != nil {
		return false, err
	}
	if taskID <= 0 || sessionID <= 0 {
		return false, errors.New("task and session are required")
	}
	raw, _ := json.Marshal(samples)
	var created bool
	err = d.QueryRowContext(ctx, `INSERT INTO recon_scope_suggestions(task_id,source_session_id,network,sample_ips)
SELECT t.id,s.id,$3::cidr,$4::jsonb FROM tasks t JOIN sessions s ON s.id=$2
WHERE t.id=$1 AND t.deleted_at IS NULL AND t.archived_at IS NULL
AND (s.created_by_task=t.id OR EXISTS(SELECT 1 FROM task_session_bindings b WHERE b.session_id=s.id AND b.task_id=t.id))
ON CONFLICT(task_id,network) DO UPDATE SET hits=recon_scope_suggestions.hits+1,last_seen=now(),
sample_ips=(SELECT COALESCE(jsonb_agg(v), '[]'::jsonb) FROM (SELECT DISTINCT v FROM jsonb_array_elements(recon_scope_suggestions.sample_ips || EXCLUDED.sample_ips) v ORDER BY v LIMIT 16) samples)
RETURNING (xmax=0)`, taskID, sessionID, network, string(raw)).Scan(&created)
	return created, err
}

func (d *DB) ReconScopeSuggestions(ctx context.Context, taskID int64, all bool) ([]*ReconScopeSuggestion, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+reconScopeColumns+` FROM recon_scope_suggestions WHERE task_id=$1 AND ($2 OR status='pending') ORDER BY id`, taskID, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ReconScopeSuggestion{}
	for rows.Next() {
		v, err := scanReconScope(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DecideReconScopeSuggestion serializes the coverage write and audit decision.
// It deliberately creates no target pin and cannot approve a different task.
func (d *DB) DecideReconScopeSuggestion(ctx context.Context, taskID, id int64, approve bool, actor, remote string) (*ReconScopeSuggestion, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var liveID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR UPDATE`, taskID).Scan(&liveID); err != nil {
		return nil, err
	}
	row, err := scanReconScope(tx.QueryRowContext(ctx, `SELECT `+reconScopeColumns+` FROM recon_scope_suggestions WHERE id=$1 AND task_id=$2 FOR UPDATE`, id, taskID))
	if err != nil {
		return nil, err
	}
	state := "dismissed"
	if approve {
		state = "approved"
	}
	if row.Status != "pending" {
		if row.Status != state {
			return nil, ErrReconScopeConflict
		}
		return row, nil
	}
	if approve {
		scoped := &AssetStore{db: d, tx: tx, company: d.Companies()}
		if _, err := scoped.AddAgentScope(taskID, "cidr", row.Network, fmt.Sprintf("operator approved passive recon suggestion #%d", id), "manual"); err != nil {
			return nil, err
		}
	}
	row, err = scanReconScope(tx.QueryRowContext(ctx, `UPDATE recon_scope_suggestions SET status=$3,decided_at=now(),decided_by=$4,decided_from=$5 WHERE id=$1 AND task_id=$2 RETURNING `+reconScopeColumns, id, taskID, state, actor, remote))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return row, nil
}

// IsReconScopeMissing lets handlers avoid disclosing cross-task row existence.
func IsReconScopeMissing(err error) bool { return errors.Is(err, sql.ErrNoRows) }
