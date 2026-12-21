package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var domainLabelRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

var relatedDomainSignalKinds = map[string]bool{
	"certificate_san": true, "same_backend": true, "favicon": true,
	"cookie": true, "icp": true, "external_link": true,
}

var ErrRelatedDomainDecisionConflict = errors.New("related-domain suggestion already has another decision")

func IsRelatedDomainSuggestionMissing(err error) bool { return errors.Is(err, sql.ErrNoRows) }

type RelatedDomainSuggestion struct {
	ID            int64      `json:"id"`
	TaskID        int64      `json:"task_id"`
	Domain        string     `json:"domain"`
	Signals       []string   `json:"signals"`
	SourceFactIDs []int64    `json:"source_fact_ids"`
	Confidence    int        `json:"confidence"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	AddedAt       *time.Time `json:"added_at,omitempty"`
}

const relatedDomainCols = `id,task_id,domain,signals::text,source_fact_ids::text,confidence,status,reason,created_at,updated_at,added_at`

func normalizeRelatedDomain(raw string) (string, error) {
	host := DomainKey(stripHostPort(strings.TrimSpace(raw)))
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		host = DomainKey(u.Hostname())
	}
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		return "", errors.New("candidate must be a DNS hostname")
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", errors.New("candidate must be a fully qualified hostname")
	}
	for _, label := range labels {
		if !domainLabelRE.MatchString(label) {
			return "", errors.New("candidate hostname is invalid")
		}
	}
	return host, nil
}

func scanRelatedDomain(row interface{ Scan(...any) error }) (*RelatedDomainSuggestion, error) {
	v := &RelatedDomainSuggestion{}
	var signalsRaw, factsRaw string
	err := row.Scan(&v.ID, &v.TaskID, &v.Domain, &signalsRaw, &factsRaw, &v.Confidence, &v.Status, &v.Reason, &v.CreatedAt, &v.UpdatedAt, &v.AddedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(signalsRaw), &v.Signals); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(factsRaw), &v.SourceFactIDs); err != nil {
		return nil, err
	}
	return v, nil
}

// RecordRelatedDomainSignal accumulates an independently sourced clue. Two
// signal classes across two confirmed facts reach the automatic-admission
// threshold. A broader relation still changes coverage scope only; target pins
// and approval checks remain a separate gate.
func (s *AssetStore) RecordRelatedDomainSignal(ctx context.Context, taskID, factID int64, rawDomain, signalKind string) (*RelatedDomainSuggestion, error) {
	domain, err := normalizeRelatedDomain(rawDomain)
	if err != nil {
		return nil, err
	}
	if taskID <= 0 || factID <= 0 || !relatedDomainSignalKinds[signalKind] {
		return nil, errors.New("task, source fact, and supported correlation signal are required")
	}
	// Only a task-local fact with evidence the server already corroborated may
	// contribute a scope-discovery clue.
	var verified bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks t JOIN exploration_nodes n ON n.exploration_id=t.exploration_id
WHERE t.id=$1 AND n.id=$2 AND n.kind='fact' AND n.payload->>'provenance' IN ('recorded_activity','operator_input') AND n.payload->>'confidence'='observed')`, taskID, factID).Scan(&verified); err != nil {
		return nil, err
	}
	if !verified {
		return nil, errors.New("related-domain clue must come from a verified task fact")
	}
	candidate := TaskScope{TaskID: taskID, Kind: "subdomain", Domain: domain}
	covered, err := s.isDomainAlreadyCovered(taskID, domain)
	if err != nil {
		return nil, err
	}
	if covered {
		return nil, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var liveTask int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR UPDATE`, taskID).Scan(&liveTask); err != nil {
		return nil, err
	}
	var signals []string
	var factIDs []int64
	status := "pending"
	var id int64
	var rawSignals, rawFacts string
	err = tx.QueryRowContext(ctx, `SELECT id,signals::text,source_fact_ids::text,status FROM related_domain_suggestions WHERE task_id=$1 AND domain=$2 FOR UPDATE`, taskID, domain).Scan(&id, &rawSignals, &rawFacts, &status)
	if err == nil {
		if err := json.Unmarshal([]byte(rawSignals), &signals); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(rawFacts), &factIDs); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if !containsString(signals, signalKind) {
		signals = append(signals, signalKind)
	}
	seenFact := false
	for _, old := range factIDs {
		if old == factID {
			seenFact = true
			break
		}
	}
	if !seenFact {
		factIDs = append(factIDs, factID)
	}
	confidence := min(100, 20*len(signals)+15*len(factIDs))
	signalsJSON, _ := json.Marshal(signals)
	factsJSON, _ := json.Marshal(factIDs)
	addedAt := any(nil)
	reason := fmt.Sprintf("Correlated %d signal class(es) across %d verified fact(s)", len(signals), len(factIDs))
	if status == "pending" && confidence >= 70 && len(signals) >= 2 && len(factIDs) >= 2 {
		scoped := &AssetStore{db: s.db, company: s.company, tx: tx}
		candidate.Source = "agent"
		candidate.Reason = "automatically added after independent related-domain signals"
		candidate.Expanded = true
		if err := scoped.upsertTaskScope(candidate); err != nil {
			return nil, err
		}
		status = "auto_added"
		addedAt = time.Now().UTC()
	}
	if id == 0 {
		if err := tx.QueryRowContext(ctx, `INSERT INTO related_domain_suggestions(task_id,domain,signals,source_fact_ids,confidence,status,reason,added_at)
VALUES($1,$2,$3::jsonb,$4::jsonb,$5,$6,$7,$8) RETURNING id`, taskID, domain, string(signalsJSON), string(factsJSON), confidence, status, reason, addedAt).Scan(&id); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE related_domain_suggestions SET signals=$2::jsonb,source_fact_ids=$3::jsonb,confidence=$4,status=$5,reason=$6,added_at=COALESCE(added_at,$7),updated_at=now() WHERE id=$1`, id, string(signalsJSON), string(factsJSON), confidence, status, reason, addedAt); err != nil {
			return nil, err
		}
	}
	row, err := scanRelatedDomain(tx.QueryRowContext(ctx, `SELECT `+relatedDomainCols+` FROM related_domain_suggestions WHERE id=$1`, id))
	if err != nil {
		return nil, err
	}
	return row, tx.Commit()
}

func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func (s *AssetStore) isDomainAlreadyCovered(taskID int64, domain string) (bool, error) {
	rows, err := s.ListTaskScope(taskID)
	if err != nil {
		return false, err
	}
	candidate := TaskScope{TaskID: taskID, Kind: "subdomain", Domain: domain}
	for _, row := range rows {
		if row.Source != "auto" && scopeRowCovers(row, candidate) {
			return true, nil
		}
	}
	if s.company != nil {
		for _, row := range rows {
			if row.Source == "auto" || row.Kind != "company" || row.CompanyID == nil || *row.CompanyID <= 0 {
				continue
			}
			var matched bool
			if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM company_scope WHERE company_id=$1 AND kind='domain' AND ($2=domain OR right($2,length(domain)+1)='.'||domain))`, *row.CompanyID, domain).Scan(&matched); err != nil {
				return false, err
			}
			if matched {
				return true, nil
			}
		}
	}
	return false, nil
}

func (d *DB) ListRelatedDomainSuggestions(ctx context.Context, taskID int64, all bool) ([]RelatedDomainSuggestion, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+relatedDomainCols+` FROM related_domain_suggestions WHERE task_id=$1 AND ($2 OR status='pending') ORDER BY confidence DESC,id`, taskID, all)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RelatedDomainSuggestion{}
	for rows.Next() {
		v, e := scanRelatedDomain(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func (d *DB) DecideRelatedDomainSuggestion(ctx context.Context, taskID, id int64, approve bool) (*RelatedDomainSuggestion, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var liveTask int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL FOR UPDATE`, taskID).Scan(&liveTask); err != nil {
		return nil, err
	}
	row, err := scanRelatedDomain(tx.QueryRowContext(ctx, `SELECT `+relatedDomainCols+` FROM related_domain_suggestions WHERE id=$1 AND task_id=$2 FOR UPDATE`, id, taskID))
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, sql.ErrNoRows
	}
	if row.Status != "pending" {
		want := "dismissed"
		if approve {
			want = "approved"
		}
		if row.Status != want {
			return nil, ErrRelatedDomainDecisionConflict
		}
		return row, nil
	}
	status := "dismissed"
	var addedAt any
	if approve {
		scope := TaskScope{TaskID: taskID, Kind: "subdomain", Domain: row.Domain, Source: "manual", Reason: "operator approved correlated related-domain suggestion"}
		scoped := &AssetStore{db: d, company: d.Companies(), tx: tx}
		if err := scoped.upsertTaskScope(scope); err != nil {
			return nil, err
		}
		status = "approved"
		addedAt = time.Now().UTC()
	}
	row, err = scanRelatedDomain(tx.QueryRowContext(ctx, `UPDATE related_domain_suggestions SET status=$3,reason=CASE WHEN $3='approved' THEN 'operator approved related-domain suggestion' ELSE 'operator dismissed related-domain suggestion' END,added_at=$4,updated_at=now() WHERE id=$1 AND task_id=$2 RETURNING `+relatedDomainCols, id, taskID, status, addedAt))
	if err != nil {
		return nil, err
	}
	return row, tx.Commit()
}
