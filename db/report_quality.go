package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

var ErrReportShortestPath = errors.New("important finding report requires reproduction.shortest_path and reproduction.actual_chain_difference; read the saved evidence, supply the minimum reproducible steps and explain any extra observed steps before saving or publishing this report")

func ImportantFindingClass(vulnclass, severity string) bool {
	if strings.EqualFold(severity, "critical") || strings.EqualFold(severity, "high") {
		return true
	}
	name := strings.NewReplacer("-", " ", "_", " ").Replace(strings.ToLower(strings.TrimSpace(vulnclass)))
	for _, kind := range []string{"rce", "remote code execution", "command injection", "sql injection", "sqli", "deserialization", "auth bypass", "authentication bypass", "idor", "bola", "arbitrary file upload", "arbitrary file write", "ssrf", "privilege escalation"} {
		if name == kind || strings.Contains(name, kind) {
			return true
		}
	}
	return false
}

func (r *Reproduction) ValidateReport(vulnclass, severity string) error {
	if !ImportantFindingClass(vulnclass, severity) {
		return nil
	}
	if r == nil || len(r.ShortestPath) == 0 || strings.TrimSpace(r.ActualChainDifference) == "" {
		return ErrReportShortestPath
	}
	if err := r.Validate(); err != nil {
		return err
	}
	return nil
}
func requireFindingReportQualityTx(ctx context.Context, tx *sql.Tx, id int64) error {
	var class, severity string
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT f.vulnclass,f.severity,COALESCE(f.reproduction,n.payload->'reproduction') FROM findings f LEFT JOIN exploration_nodes n ON n.id=f.node_id WHERE f.id=$1`, id).Scan(&class, &severity, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil {
		return err
	}
	var reproduction *Reproduction
	if len(raw) > 0 && json.Unmarshal(raw, &reproduction) != nil {
		return ErrReproduction
	}
	return reproduction.ValidateReport(class, severity)
}
