package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const RouteRecheckArbiterAgentKey = "recheck_arbiter"

type RouteReview struct {
	ID                     int64           `json:"id"`
	TaskID                 int64           `json:"task_id"`
	SourceFactID           int64           `json:"source_fact_id"`
	HypothesisID           int64           `json:"hypothesis_id,omitempty"`
	RouteKey               string          `json:"route_key"`
	ExecutorMatrix         json.RawMessage `json:"executor_matrix"`
	ReviewMatrix           json.RawMessage `json:"review_matrix,omitempty"`
	Status                 string          `json:"status"`
	ReviewerConversationID *int64          `json:"reviewer_conversation_id,omitempty"`
	ReviewSummary          string          `json:"review_summary,omitempty"`
	ReviewEvidence         string          `json:"review_evidence,omitempty"`
	AbnormalCount          int             `json:"abnormal_count"`
	DispatchCount          int             `json:"dispatch_count"`
	LastDispatchedAt       *time.Time      `json:"last_dispatched_at,omitempty"`
	CreatedAt              time.Time       `json:"created_at"`
	UpdatedAt              time.Time       `json:"updated_at"`
	ReviewedAt             *time.Time      `json:"reviewed_at,omitempty"`
}

const routeReviewColumns = `id,task_id,source_fact_id,COALESCE(hypothesis_id,0),route_key,executor_matrix,review_matrix,status,reviewer_conversation_id,review_summary,review_evidence,abnormal_count,dispatch_count,last_dispatched_at,created_at,updated_at,reviewed_at`

func scanRouteReview(row interface{ Scan(...any) error }) (*RouteReview, error) {
	r := &RouteReview{}
	err := row.Scan(&r.ID, &r.TaskID, &r.SourceFactID, &r.HypothesisID, &r.RouteKey, &r.ExecutorMatrix, &r.ReviewMatrix, &r.Status, &r.ReviewerConversationID, &r.ReviewSummary, &r.ReviewEvidence, &r.AbnormalCount, &r.DispatchCount, &r.LastDispatchedAt, &r.CreatedAt, &r.UpdatedAt, &r.ReviewedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// CreateRouteReviewCandidate keeps an executor's negative route record pending
// independent review. It does not close a hypothesis or change task scope.
func (s *ExplorationStore) CreateRouteReviewCandidate(ctx context.Context, sourceFactID, hypothesisID int64, routeKey string, matrix json.RawMessage) (*RouteReview, error) {
	if s == nil || sourceFactID <= 0 || strings.TrimSpace(routeKey) == "" || !json.Valid(matrix) {
		return nil, errors.New("source fact, route key, and a valid route matrix are required")
	}
	var taskID int64
	if err := s.db.QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN exploration_nodes n ON n.exploration_id=t.exploration_id WHERE t.exploration_id=$1 AND t.deleted_at IS NULL AND n.id=$2 AND n.kind='fact'`, s.expID, sourceFactID).Scan(&taskID); err != nil {
		return nil, err
	}
	return scanRouteReview(s.db.QueryRowContext(ctx, `INSERT INTO route_reviews(task_id,source_fact_id,hypothesis_id,route_key,executor_matrix)
VALUES($1,$2,NULLIF($3,0),$4,$5::jsonb) ON CONFLICT(source_fact_id) DO UPDATE SET source_fact_id=EXCLUDED.source_fact_id RETURNING `+routeReviewColumns, taskID, sourceFactID, hypothesisID, strings.TrimSpace(routeKey), string(matrix)))
}

func (d *DB) ClaimRouteReviewDispatches(ctx context.Context, limit int) ([]*RouteReview, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `WITH claimed AS (
 SELECT id FROM route_reviews WHERE status IN ('pending','running')
  AND (last_dispatched_at IS NULL OR last_dispatched_at < now()-interval '20 minutes')
 ORDER BY id FOR UPDATE SKIP LOCKED LIMIT $1
)
UPDATE route_reviews r SET status='running',dispatch_count=r.dispatch_count+1,last_dispatched_at=now(),updated_at=now()
FROM claimed WHERE r.id=claimed.id RETURNING r.id,r.task_id,r.source_fact_id,COALESCE(r.hypothesis_id,0),r.route_key,r.executor_matrix,r.review_matrix,r.status,r.reviewer_conversation_id,r.review_summary,r.review_evidence,r.abnormal_count,r.dispatch_count,r.last_dispatched_at,r.created_at,r.updated_at,r.reviewed_at`, limit)
	if err != nil {
		return nil, err
	}
	out := []*RouteReview{}
	for rows.Next() {
		r, e := scanRouteReview(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out = append(out, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DB) ReleaseRouteReviewDispatch(ctx context.Context, id int64) error {
	_, err := d.ExecContext(ctx, `UPDATE route_reviews SET status='pending',last_dispatched_at=NULL,updated_at=now() WHERE id=$1 AND status='running' AND reviewer_conversation_id IS NULL`, id)
	return err
}

type RouteReviewAttempt struct {
	Variant  string `json:"variant"`
	Identity string `json:"identity"`
	Method   string `json:"method"`
	Status   int    `json:"status,omitempty"`
	Error    string `json:"error,omitempty"`
	Evidence string `json:"evidence"`
}

func abnormalRouteAttempt(a RouteReviewAttempt) bool {
	e := strings.ToLower(a.Error)
	return a.Status == 429 || a.Status >= 500 || strings.Contains(e, "timeout") || strings.Contains(e, "timed out") || strings.Contains(e, "超时")
}

func validConfirmedRouteAttempts(attempts []RouteReviewAttempt) (int, error) {
	variants, identities, methods := map[string]bool{}, map[string]bool{}, map[string]bool{}
	abnormal := 0
	for _, a := range attempts {
		if strings.TrimSpace(a.Variant) == "" || strings.TrimSpace(a.Identity) == "" || strings.TrimSpace(a.Method) == "" || strings.TrimSpace(a.Evidence) == "" {
			return 0, errors.New("each independent route attempt needs variant, identity, method, and evidence")
		}
		variants[a.Variant] = true
		identities[a.Identity] = true
		methods[a.Method] = true
		if abnormalRouteAttempt(a) {
			abnormal++
		}
	}
	if len(variants) < 3 || len(identities) < 2 || len(methods) < 2 || abnormal >= 2 {
		return abnormal, fmt.Errorf("route exhaustion is unverified: need 3 variants, changed identity and method, and fewer than 2 abnormal responses; got variants=%d identities=%d methods=%d abnormal=%d", len(variants), len(identities), len(methods), abnormal)
	}
	return abnormal, nil
}

// RecordRouteReview accepts final route disposition only from the persisted
// task-bound arbiter conversation and checks the independently submitted runs.
func (d *DB) RecordRouteReview(ctx context.Context, explorationID, reviewID, conversationID int64, verdict string, attempts []RouteReviewAttempt, summary, evidence string) (*RouteReview, error) {
	if conversationID <= 0 {
		return nil, errors.New("reviewer conversation is required")
	}
	verdict = strings.TrimSpace(verdict)
	if verdict != "confirmed_exhausted" && verdict != "not_exhausted" && verdict != "unverified" {
		return nil, errors.New("verdict must be confirmed_exhausted, not_exhausted, or unverified")
	}
	if strings.TrimSpace(summary) == "" || strings.TrimSpace(evidence) == "" {
		return nil, errors.New("review summary and evidence are required")
	}
	abnormal := 0
	if verdict == "confirmed_exhausted" {
		var validationErr error
		abnormal, validationErr = validConfirmedRouteAttempts(attempts)
		if validationErr != nil {
			return nil, validationErr
		}
	}
	for _, a := range attempts {
		if strings.TrimSpace(a.Variant) == "" || strings.TrimSpace(a.Identity) == "" || strings.TrimSpace(a.Method) == "" || strings.TrimSpace(a.Evidence) == "" {
			return nil, errors.New("each route review attempt needs variant, identity, method, and evidence")
		}
	}
	raw, err := json.Marshal(attempts)
	if err != nil {
		return nil, err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var taskID int64
	if err := tx.QueryRowContext(ctx, `SELECT x.task_id FROM task_expert_conversations x JOIN tasks t ON t.id=x.task_id WHERE x.conversation_id=$1 AND x.agent_key=$2 AND t.exploration_id=$3`, conversationID, RouteRecheckArbiterAgentKey, explorationID).Scan(&taskID); err != nil {
		return nil, errors.New("review conversation is not bound to the route arbiter for this task")
	}
	for i, attempt := range attempts {
		var recorded bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM conversation_activities WHERE conversation_id=$1 AND position($2 in COALESCE(summary,'')||E'\\n'||COALESCE(detail,''))>0)`, conversationID, attempt.Evidence).Scan(&recorded); err != nil {
			return nil, err
		}
		if !recorded {
			return nil, fmt.Errorf("attempt %d evidence is not present in this arbiter conversation", i+1)
		}
	}
	row, err := scanRouteReview(tx.QueryRowContext(ctx, `SELECT `+routeReviewColumns+` FROM route_reviews WHERE id=$1 AND task_id=$2 FOR UPDATE`, reviewID, taskID))
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, sql.ErrNoRows
	}
	if row.Status != "pending" && row.Status != "running" {
		return nil, errors.New("route review already has a final disposition")
	}
	row, err = scanRouteReview(tx.QueryRowContext(ctx, `UPDATE route_reviews SET status=$3,review_matrix=$4::jsonb,reviewer_conversation_id=$5,review_summary=$6,review_evidence=$7,abnormal_count=$8,reviewed_at=now(),updated_at=now() WHERE id=$1 AND task_id=$2 RETURNING `+routeReviewColumns, reviewID, taskID, verdict, string(raw), conversationID, summary, evidence, abnormal))
	if err != nil {
		return nil, err
	}
	return row, tx.Commit()
}

func (d *DB) ListTaskRouteReviews(ctx context.Context, taskID int64) ([]*RouteReview, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+routeReviewColumns+` FROM route_reviews WHERE task_id=$1 ORDER BY id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*RouteReview{}
	for rows.Next() {
		r, e := scanRouteReview(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *ExplorationStore) ListRouteReviews(ctx context.Context) ([]*RouteReview, error) {
	if s == nil {
		return nil, errors.New("route review store unavailable")
	}
	var taskID int64
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM tasks WHERE exploration_id=$1 AND deleted_at IS NULL`, s.expID).Scan(&taskID); err != nil {
		return nil, err
	}
	return s.db.ListTaskRouteReviews(ctx, taskID)
}

func (s *ExplorationStore) RecordRouteReview(ctx context.Context, reviewID, conversationID int64, verdict string, attempts []RouteReviewAttempt, summary, evidence string) (*RouteReview, error) {
	if s == nil {
		return nil, errors.New("route review store unavailable")
	}
	return s.db.RecordRouteReview(ctx, s.expID, reviewID, conversationID, verdict, attempts, summary, evidence)
}

func (s *ExplorationStore) HasConfirmedRouteReview(hypothesisID int64, routeKey string) (bool, error) {
	if s == nil || hypothesisID <= 0 {
		return false, nil
	}
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM route_reviews WHERE task_id=(SELECT id FROM tasks WHERE exploration_id=$1 AND deleted_at IS NULL) AND hypothesis_id=$2 AND route_key=$3 AND status='confirmed_exhausted')`, s.expID, hypothesisID, strings.TrimSpace(routeKey)).Scan(&ok)
	return ok, err
}

func (s *ExplorationStore) HasConfirmedRouteReviewForFact(factID int64) (bool, error) {
	if s == nil || factID <= 0 {
		return false, nil
	}
	var ok bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM route_reviews r JOIN exploration_nodes n ON n.id=r.source_fact_id WHERE r.source_fact_id=$1 AND n.exploration_id=$2 AND r.status='confirmed_exhausted')`, factID, s.expID).Scan(&ok)
	return ok, err
}

func (s *ExplorationStore) ConfirmedRouteReviews(reviewIDs []int64) (bool, error) {
	if s == nil || len(reviewIDs) == 0 {
		return false, nil
	}
	seen := map[int64]bool{}
	for _, id := range reviewIDs {
		if id <= 0 {
			return false, nil
		}
		seen[id] = true
	}
	var taskID int64
	if err := s.db.QueryRow(`SELECT id FROM tasks WHERE exploration_id=$1 AND deleted_at IS NULL`, s.expID).Scan(&taskID); err != nil {
		return false, err
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM route_reviews WHERE task_id=$1 AND id=ANY($2::bigint[]) AND status='confirmed_exhausted'`, taskID, reviewIDs).Scan(&count); err != nil {
		return false, err
	}
	return count == len(seen), nil
}
