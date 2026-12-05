package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/hexsen929/openai/honeydetect"
)

var ErrHoneypotAssessment = errors.New("invalid honeypot assessment")
var ErrHoneypotAsset = errors.New("service asset not found")

type HoneypotSignal struct {
	Source     string                 `json:"source"`
	Assessment honeydetect.Assessment `json:"assessment"`
	UpdatedAt  time.Time              `json:"updated_at"`
}

type HoneypotAsset struct {
	ID      int64            `json:"asset_id"`
	Label   string           `json:"label"`
	Score   float64          `json:"score"`
	Status  string           `json:"status"`
	Signals []HoneypotSignal `json:"signals"`
}

// SaveHoneypotAssessment replaces only this source's latest assessment. A later
// non-match does not erase another source's observation or pretend it is safe.
// The table deliberately cannot hold a raw banner, response body or certificate.
func (s *AssetStore) SaveHoneypotAssessment(ctx context.Context, assetID int64, source string, a honeydetect.Assessment) error {
	if assetID <= 0 || (source != "agent_reported" && source != "http_enrichment") || math.IsNaN(a.Score) || math.IsInf(a.Score, 0) || a.Score < 0 || a.Score > 1 || len(a.Matches) > 256 {
		return ErrHoneypotAssessment
	}
	if (a.Status != "unknown" && a.Status != "no_signature_match" && a.Status != "suspected") || ((a.Score > 0) != (a.Status == "suspected")) || ((len(a.Matches) > 0) != (a.Score > 0)) {
		return ErrHoneypotAssessment
	}
	a.Caveat = honeydetect.Caveat
	raw, err := json.Marshal(a)
	if err != nil || len(raw) > 64<<10 {
		return ErrHoneypotAssessment
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO asset_honeypot_signals(asset_id,source,score,assessment)
SELECT id,$2,$3,$4::jsonb FROM assets WHERE id=$1 AND type='service'
ON CONFLICT(asset_id,source) DO UPDATE SET score=EXCLUDED.score,assessment=EXCLUDED.assessment,updated_at=now()`, assetID, source, a.Score, string(raw))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrHoneypotAsset
	}
	return err
}

func (s *AssetStore) HoneypotSignalsByTask(ctx context.Context, taskID int64, limit int) ([]HoneypotAsset, error) {
	if taskID <= 0 {
		return []HoneypotAsset{}, nil
	}
	return s.queryHoneypotSignals(ctx, `$1=ANY(a.task_ids)`, []any{taskID}, limit)
}

func (s *AssetStore) HoneypotSignalsByAssetIDs(ctx context.Context, ids []int64) ([]HoneypotAsset, error) {
	if len(ids) == 0 {
		return []HoneypotAsset{}, nil
	}
	if len(ids) > 200 {
		return nil, ErrHoneypotAssessment
	}
	args := make([]any, len(ids))
	placeholders := make([]string, len(ids))
	for i, id := range ids {
		if id <= 0 {
			return nil, ErrHoneypotAssessment
		}
		args[i] = id
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}
	return s.queryHoneypotSignals(ctx, `a.id IN (`+strings.Join(placeholders, ",")+`)`, args, len(ids))
}

func (s *AssetStore) UnassessedHoneypotServicesByTask(ctx context.Context, taskID int64) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM assets a WHERE a.type='service' AND $1=ANY(a.task_ids)
AND NOT EXISTS(SELECT 1 FROM asset_honeypot_signals s WHERE s.asset_id=a.id)`, taskID).Scan(&count)
	return count, err
}

// filter is an internal constant plus generated positional placeholders, never
// user SQL. Limit counts assets, so both observation sources remain visible.
func (s *AssetStore) queryHoneypotSignals(ctx context.Context, filter string, args []any, limit int) ([]HoneypotAsset, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	args = append(args, limit)
	query := `WITH chosen AS (
SELECT a.id,max(s.score) AS score FROM assets a JOIN asset_honeypot_signals s ON s.asset_id=a.id
WHERE ` + filter + ` GROUP BY a.id ORDER BY score DESC,a.id DESC LIMIT $` + strconv.Itoa(len(args)) + `)
SELECT a.id,COALESCE(a.domain,''),COALESCE(a.ip,''),a.port,s.source,s.assessment,s.updated_at
FROM chosen c JOIN assets a ON a.id=c.id JOIN asset_honeypot_signals s ON s.asset_id=a.id
ORDER BY c.score DESC,a.id DESC,s.source`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HoneypotAsset{}
	indices := map[int64]int{}
	for rows.Next() {
		var id int64
		var domain, ip string
		var port sql.NullInt64
		var signal HoneypotSignal
		var raw []byte
		if err := rows.Scan(&id, &domain, &ip, &port, &signal.Source, &raw, &signal.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &signal.Assessment); err != nil {
			return nil, err
		}
		index, ok := indices[id]
		if !ok {
			label := domain
			if label == "" {
				label = ip
			}
			if label == "" {
				label = fmt.Sprintf("service #%d", id)
			}
			if port.Valid {
				label = net.JoinHostPort(label, strconv.FormatInt(port.Int64, 10))
			}
			index = len(out)
			indices[id] = index
			out = append(out, HoneypotAsset{ID: id, Label: label, Status: "unknown", Signals: []HoneypotSignal{}})
		}
		asset := &out[index]
		asset.Signals = append(asset.Signals, signal)
		if signal.Assessment.Score > asset.Score {
			asset.Score = signal.Assessment.Score
		}
		if asset.Score > 0 {
			asset.Status = "suspected"
		} else if signal.Assessment.Status == "no_signature_match" && asset.Status == "unknown" {
			asset.Status = "no_signature_match"
		}
	}
	return out, rows.Err()
}
