package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Reproduction records observed actions independently of prose reports. Traffic
// IDs must already belong to this finding's evidence snapshots; never inferred.
type Reproduction struct {
	EntryPoint            string             `json:"entry_point"`
	Prerequisites         []string           `json:"prerequisites"`
	Steps                 []ReproductionStep `json:"steps"`
	ShortestPath          []ShortestPathStep `json:"shortest_path,omitempty"`
	ActualChainDifference string             `json:"actual_chain_difference,omitempty"`
	Provenance            string             `json:"provenance"`
}
type ReproductionStep struct {
	Title      string   `json:"title"`
	Request    string   `json:"request"`
	Response   string   `json:"response"`
	Expected   string   `json:"expected"`
	Proves     string   `json:"proves"`
	TrafficIDs []string `json:"traffic_ids"`
}
type ShortestPathStep struct {
	Title    string `json:"title"`
	Request  string `json:"request"`
	Expected string `json:"expected"`
	Proves   string `json:"proves"`
}

var ErrReproduction = errors.New("reproduction is invalid, oversized or references unbound traffic")
var ErrReproductionInUse = errors.New("reproduction still references this traffic; remove the reference from the saved steps first")

// Called while the finding is locked by LockFindingEvidenceTx, so saving steps
// and removing their last bound source cannot race each other.
func checkReproductionUnbind(tx *sql.Tx, findingID, bindingID int64) error {
	var raw []byte
	var source string
	err := tx.QueryRow(`SELECT f.reproduction,s.source_traffic_id
FROM findings f JOIN finding_traffic_bindings b ON b.finding_id=f.id
JOIN traffic_evidence_snapshots s ON s.id=b.snapshot_id
WHERE f.id=$1 AND b.id=$2`, findingID, bindingID).Scan(&raw, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrEvidenceNotFound
	}
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	var reproduction Reproduction
	if json.Unmarshal(raw, &reproduction) != nil {
		return ErrReproduction
	}
	for _, step := range reproduction.Steps {
		for _, id := range step.TrafficIDs {
			if id != source {
				continue
			}
			var other bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_traffic_bindings b
JOIN traffic_evidence_snapshots s ON s.id=b.snapshot_id
WHERE b.finding_id=$1 AND b.id<>$2 AND s.source_traffic_id=$3)`, findingID, bindingID, source).Scan(&other); err != nil {
				return err
			}
			if !other {
				return ErrReproductionInUse
			}
			return nil
		}
	}
	return nil
}

func (r *Reproduction) Validate() error {
	if r == nil {
		return nil
	}
	text := func(s string, n int) bool {
		if len(s) > n || !utf8.ValidString(s) {
			return false
		}
		for _, r := range s {
			if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0xfffe || r == 0xffff {
				return false
			}
		}
		return true
	}
	if !text(r.EntryPoint, 2000) || !text(r.Provenance, 4000) || len(r.Prerequisites) > 16 || len(r.Steps) < 1 || len(r.Steps) > 32 {
		return ErrReproduction
	}
	if len(r.ShortestPath) > 5 || !text(r.ActualChainDifference, 2000) {
		return ErrReproduction
	}
	for _, step := range r.ShortestPath {
		if strings.TrimSpace(step.Title) == "" || strings.TrimSpace(step.Request) == "" || strings.TrimSpace(step.Expected) == "" ||
			!text(step.Title, 500) || !text(step.Request, 16000) || !text(step.Expected, 2000) || !text(step.Proves, 2000) {
			return ErrReproduction
		}
	}
	if len(r.ShortestPath) > 0 && len(r.Steps) > 2*len(r.ShortestPath) && len([]rune(strings.TrimSpace(r.ActualChainDifference))) < 10 {
		return ErrReproduction
	}
	for _, p := range r.Prerequisites {
		if !text(p, 2000) {
			return ErrReproduction
		}
	}
	for _, s := range r.Steps {
		if strings.TrimSpace(s.Title) == "" || !text(s.Title, 500) || !text(s.Request, 16000) || !text(s.Response, 16000) || !text(s.Expected, 2000) || !text(s.Proves, 2000) || len(s.TrafficIDs) > 8 {
			return ErrReproduction
		}
		for _, id := range s.TrafficIDs {
			if strings.TrimSpace(id) == "" || !text(id, 256) {
				return ErrReproduction
			}
		}
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > 128<<10 {
		return ErrReproduction
	}
	return nil
}

func saveReproductionTx(ctx context.Context, tx *sql.Tx, id int64, r *Reproduction) error {
	if r == nil {
		return nil
	}
	if err := r.Validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, step := range r.Steps {
		for _, ref := range step.TrafficIDs {
			if seen[ref] {
				continue
			}
			seen[ref] = true
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM finding_traffic_bindings b JOIN traffic_evidence_snapshots s ON s.id=b.snapshot_id WHERE b.finding_id=$1 AND s.source_traffic_id=$2)`, id, ref).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrReproduction
			}
		}
	}
	raw, _ := json.Marshal(r)
	var nodeID sql.NullInt64
	err := tx.QueryRowContext(ctx, `UPDATE findings SET reproduction=$2::jsonb,evidence_version=evidence_version+1 WHERE id=$1 RETURNING node_id`, id, string(raw)).Scan(&nodeID)
	if err != nil {
		return err
	}
	if nodeID.Valid {
		_, err = tx.ExecContext(ctx, `UPDATE exploration_nodes SET payload=jsonb_set(payload,'{reproduction}',$2::jsonb),updated_at=now() WHERE id=$1 AND kind='finding'`, nodeID.Int64, string(raw))
	}
	return err
}

func (d *DB) SaveFindingReproduction(ctx context.Context, id, version int64, r *Reproduction) error {
	if r == nil || r.Validate() != nil {
		return ErrReproduction
	}
	return d.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
		if err := LockFindingEvidenceTx(tx, id, &version); err != nil {
			return err
		}
		return saveReproductionTx(ctx, tx, id, r)
	})
}
