package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
)

type EvalSample struct {
	ID         int64     `json:"id"`
	SHA256     string    `json:"sha256"`
	Kind       string    `json:"kind"`
	Size       int64     `json:"size"`
	SourceKind string    `json:"source_kind"`
	SourceRef  string    `json:"source_ref"`
	Trust      string    `json:"trust"`
	Note       string    `json:"note"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}
type EvalClue struct {
	ID          int64     `json:"id"`
	SampleID    int64     `json:"sample_id"`
	ClueType    string    `json:"clue_type"`
	Pattern     string    `json:"pattern"`
	PatternHash string    `json:"pattern_hash"`
	MaskedValue string    `json:"masked_value"`
	Evidence    string    `json:"evidence"`
	Confidence  string    `json:"confidence"`
	Verdict     string    `json:"verdict"`
	VerifiedBy  string    `json:"verified_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
type EvalRule struct {
	ID          int64     `json:"id"`
	ClueType    string    `json:"clue_type"`
	PatternHash string    `json:"pattern_hash"`
	Pattern     string    `json:"pattern"`
	Support     int       `json:"support"`
	Precision   float64   `json:"precision"`
	SourceKinds string    `json:"source_kinds"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const evalSampleCols = `id,sha256,kind,size,source_kind,source_ref,trust,note,created_at,updated_at`
const evalClueCols = `id,sample_id,clue_type,pattern,pattern_hash,masked_value,evidence,confidence,verdict,verified_by,created_at,updated_at`
const evalRuleCols = `id,clue_type,pattern_hash,pattern,support,precision,source_kinds,status,created_at,updated_at`

func scanEvalSample(row interface{ Scan(...any) error }) (*EvalSample, error) {
	v := &EvalSample{}
	err := row.Scan(&v.ID, &v.SHA256, &v.Kind, &v.Size, &v.SourceKind, &v.SourceRef, &v.Trust, &v.Note, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}
func scanEvalClue(row interface{ Scan(...any) error }) (*EvalClue, error) {
	v := &EvalClue{}
	err := row.Scan(&v.ID, &v.SampleID, &v.ClueType, &v.Pattern, &v.PatternHash, &v.MaskedValue, &v.Evidence, &v.Confidence, &v.Verdict, &v.VerifiedBy, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}
func scanEvalRule(row interface{ Scan(...any) error }) (*EvalRule, error) {
	v := &EvalRule{}
	err := row.Scan(&v.ID, &v.ClueType, &v.PatternHash, &v.Pattern, &v.Support, &v.Precision, &v.SourceKinds, &v.Status, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (d *DB) AddEvalSample(ctx context.Context, hash, kind string, size int64, sourceKind, sourceRef, note string) (*EvalSample, error) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if len(hash) != 64 {
		return nil, errors.New("sha256 must contain exactly 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return nil, errors.New("sha256 must be hexadecimal")
	}
	if strings.TrimSpace(kind) == "" || size < 0 || strings.TrimSpace(sourceKind) == "" || strings.TrimSpace(sourceRef) == "" {
		return nil, errors.New("kind, non-negative size, source_kind, and source_ref are required")
	}
	if len(kind) > 120 || len(sourceKind) > 120 || len(sourceRef) > 2000 || len(note) > 4000 {
		return nil, errors.New("evaluation sample metadata exceeds size limits")
	}
	if _, err := d.ExecContext(ctx, `INSERT INTO eval_samples(sha256,kind,size,source_kind,source_ref,note) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(sha256) DO NOTHING`, hash, strings.TrimSpace(kind), size, strings.TrimSpace(sourceKind), strings.TrimSpace(sourceRef), strings.TrimSpace(note)); err != nil {
		return nil, err
	}
	return scanEvalSample(d.QueryRowContext(ctx, `SELECT `+evalSampleCols+` FROM eval_samples WHERE sha256=$1`, hash))
}

var secretLikePattern = regexp.MustCompile(`(?i)(api[_-]?key\s*[:=]\s*\S{8,}|token\s*[:=]\s*\S{16,}|password\s*[:=]\s*\S{4,}|-----BEGIN [A-Z ]+PRIVATE KEY-----)`)

func (d *DB) AddEvalClue(ctx context.Context, sampleID int64, clueType, pattern, maskedValue, evidence, confidence string) (*EvalClue, error) {
	clueType = strings.ToLower(strings.TrimSpace(clueType))
	pattern = strings.TrimSpace(pattern)
	maskedValue = strings.TrimSpace(maskedValue)
	evidence = strings.TrimSpace(evidence)
	confidence = strings.ToLower(strings.TrimSpace(confidence))
	if sampleID <= 0 || clueType == "" || pattern == "" || len(clueType) > 120 || len(pattern) > 4000 || len(evidence) > 4000 || len(maskedValue) > 1000 || evidence == "" {
		return nil, errors.New("sample_id, clue_type, pattern, and bounded evidence are required")
	}
	if secretLikePattern.MatchString(pattern) || secretLikePattern.MatchString(evidence) || secretLikePattern.MatchString(maskedValue) {
		return nil, errors.New("raw secret-like values cannot be stored in evaluation clues; redact them first")
	}
	if strings.Contains(clueType, "secret") || strings.Contains(clueType, "credential") || strings.Contains(clueType, "token") {
		if maskedValue == "" || (!strings.ContainsAny(maskedValue, "*…") && !strings.Contains(strings.ToLower(maskedValue), "redacted") && !strings.Contains(strings.ToLower(maskedValue), "masked")) {
			return nil, errors.New("secret-like clues require a masked_value")
		}
	}
	if confidence != "" && confidence != "inferred" && confidence != "observed" {
		return nil, errors.New("confidence must be inferred or observed")
	}
	if confidence == "" {
		confidence = "inferred"
	}
	sum := sha256.Sum256([]byte(clueType + "\x00" + pattern))
	hash := hex.EncodeToString(sum[:])
	row, err := scanEvalClue(d.QueryRowContext(ctx, `INSERT INTO eval_clues(sample_id,clue_type,pattern,pattern_hash,masked_value,evidence,confidence) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(sample_id,clue_type,pattern_hash) DO UPDATE SET masked_value=EXCLUDED.masked_value,evidence=EXCLUDED.evidence,confidence=EXCLUDED.confidence,updated_at=now() RETURNING `+evalClueCols, sampleID, clueType, pattern, hash, maskedValue, evidence, confidence))
	return row, err
}

func (d *DB) ReviewEvalClue(ctx context.Context, id int64, verdict, reviewer string) (*EvalClue, *EvalRule, error) {
	if verdict != "verified" && verdict != "rejected" {
		return nil, nil, errors.New("verdict must be verified or rejected")
	}
	if strings.TrimSpace(reviewer) == "" {
		return nil, nil, errors.New("reviewer is required")
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	var sampleID int64
	if err := tx.QueryRowContext(ctx, `SELECT sample_id FROM eval_clues WHERE id=$1`, id).Scan(&sampleID); err != nil {
		return nil, nil, err
	}
	var trust string
	if err := tx.QueryRowContext(ctx, `SELECT trust FROM eval_samples WHERE id=$1 FOR UPDATE`, sampleID).Scan(&trust); err != nil {
		return nil, nil, err
	}
	if trust == "quarantine" {
		return nil, nil, errors.New("quarantined samples cannot supply rule evidence")
	}
	clue, err := scanEvalClue(tx.QueryRowContext(ctx, `SELECT `+evalClueCols+` FROM eval_clues WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return nil, nil, err
	}
	if clue == nil {
		return nil, nil, sql.ErrNoRows
	}
	clue, err = scanEvalClue(tx.QueryRowContext(ctx, `UPDATE eval_clues SET verdict=$2,verified_by=$3,updated_at=now() WHERE id=$1 RETURNING `+evalClueCols, id, verdict, reviewer))
	if err != nil {
		return nil, nil, err
	}
	rule, err := recomputeEvalRule(ctx, tx, clue.ClueType, clue.PatternHash)
	if err != nil {
		return nil, nil, err
	}
	return clue, rule, tx.Commit()
}

func recomputeEvalRule(ctx context.Context, tx *sql.Tx, clueType, patternHash string) (*EvalRule, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "eval-rule:"+clueType+":"+patternHash); err != nil {
		return nil, err
	}
	var pattern string
	if err := tx.QueryRowContext(ctx, `SELECT pattern FROM eval_clues WHERE clue_type=$1 AND pattern_hash=$2 ORDER BY CASE verdict WHEN 'verified' THEN 0 WHEN 'rejected' THEN 1 ELSE 2 END,id LIMIT 1`, clueType, patternHash).Scan(&pattern); err != nil {
		return nil, err
	}
	var support, verified, rejected, sources int
	if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT c.sample_id),count(DISTINCT c.sample_id) FILTER(WHERE c.verdict='verified'),count(DISTINCT c.sample_id) FILTER(WHERE c.verdict='rejected'),count(DISTINCT s.source_kind) FILTER(WHERE c.verdict='verified') FROM eval_clues c JOIN eval_samples s ON s.id=c.sample_id WHERE c.clue_type=$1 AND c.pattern_hash=$2 AND s.trust<>'quarantine' AND c.verdict IN ('verified','rejected')`, clueType, patternHash).Scan(&support, &verified, &rejected, &sources); err != nil {
		return nil, err
	}
	precision := 0.0
	if verified+rejected > 0 {
		precision = float64(verified) / float64(verified+rejected)
	}
	status := "candidate"
	if support >= 5 && sources >= 3 && precision >= 0.9 {
		status = "active"
	}
	sourceKinds := ""
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(string_agg(DISTINCT s.source_kind,',' ORDER BY s.source_kind),'') FROM eval_clues c JOIN eval_samples s ON s.id=c.sample_id WHERE c.clue_type=$1 AND c.pattern_hash=$2 AND s.trust<>'quarantine' AND c.verdict='verified'`, clueType, patternHash).Scan(&sourceKinds); err != nil {
		return nil, err
	}
	rule, err := scanEvalRule(tx.QueryRowContext(ctx, `INSERT INTO eval_rules(clue_type,pattern_hash,pattern,support,precision,source_kinds,status) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(clue_type,pattern_hash) DO UPDATE SET pattern=EXCLUDED.pattern,support=EXCLUDED.support,precision=EXCLUDED.precision,source_kinds=EXCLUDED.source_kinds,status=CASE WHEN eval_rules.status='retired' THEN 'retired' ELSE EXCLUDED.status END,updated_at=now() RETURNING `+evalRuleCols, clueType, patternHash, pattern, support, precision, sourceKinds, status))
	if err != nil {
		return nil, err
	}
	return rule, nil
}

func (d *DB) SetEvalSampleTrust(ctx context.Context, id int64, trust, reviewer string) (*EvalSample, error) {
	if trust != "t0" && trust != "t1" && trust != "t2" && trust != "quarantine" {
		return nil, errors.New("trust must be t0, t1, t2, or quarantine")
	}
	if strings.TrimSpace(reviewer) == "" {
		return nil, errors.New("reviewer is required")
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var current string
	if err := tx.QueryRowContext(ctx, `SELECT trust FROM eval_samples WHERE id=$1 FOR UPDATE`, id).Scan(&current); err != nil {
		return nil, err
	}
	if current == "quarantine" && trust != "quarantine" && trust != "t0" {
		return nil, errors.New("release a quarantined sample to t0 before review and promotion")
	}
	if trust == "t2" && current != "t1" && current != "t2" {
		return nil, errors.New("promote a reviewed t1 sample before requesting t2")
	}
	if trust == "t1" {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM eval_clues WHERE sample_id=$1 AND verdict='verified'`, id).Scan(&n); err != nil {
			return nil, err
		}
		if n < 1 {
			return nil, errors.New("t0 sample needs an independently verified clue before promotion to t1")
		}
	}
	if trust == "t2" {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM eval_clues c JOIN eval_rules r ON r.clue_type=c.clue_type AND r.pattern_hash=c.pattern_hash WHERE c.sample_id=$1 AND c.verdict='verified' AND r.status='active'`, id).Scan(&n); err != nil {
			return nil, err
		}
		if n < 1 {
			return nil, errors.New("t1 sample needs a verified clue supported by an active multi-source rule before promotion to t2")
		}
	}
	row, err := scanEvalSample(tx.QueryRowContext(ctx, `UPDATE eval_samples SET trust=$2,updated_at=now() WHERE id=$1 RETURNING `+evalSampleCols, id, trust))
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT clue_type,pattern_hash FROM eval_clues WHERE sample_id=$1 ORDER BY clue_type,pattern_hash`, id)
	if err != nil {
		return nil, err
	}
	type key struct{ typ, hash string }
	keys := []key{}
	for rows.Next() {
		var k key
		if err := rows.Scan(&k.typ, &k.hash); err != nil {
			rows.Close()
			return nil, err
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, k := range keys {
		if _, err := recomputeEvalRule(ctx, tx, k.typ, k.hash); err != nil {
			return nil, err
		}
	}
	return row, tx.Commit()
}

func (d *DB) ListEvalSamples(ctx context.Context, limit int) ([]EvalSample, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.QueryContext(ctx, `SELECT `+evalSampleCols+` FROM eval_samples ORDER BY updated_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalSample{}
	for rows.Next() {
		v, e := scanEvalSample(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}
func (d *DB) ListEvalClues(ctx context.Context, sampleID int64) ([]EvalClue, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+evalClueCols+` FROM eval_clues WHERE sample_id=$1 ORDER BY id`, sampleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalClue{}
	for rows.Next() {
		v, e := scanEvalClue(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}
func (d *DB) ListEvalRules(ctx context.Context) ([]EvalRule, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+evalRuleCols+` FROM eval_rules ORDER BY status,clue_type,pattern_hash`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EvalRule{}
	for rows.Next() {
		v, e := scanEvalRule(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}
