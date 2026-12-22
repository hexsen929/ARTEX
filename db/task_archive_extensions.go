package db

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/hexsen929/openai/honeydetect"
)

type taskArchiveTableQuery struct {
	name  string
	query string
	args  []any
}

var taskArchiveExtensionTables = []string{"recon_scope_suggestions", "related_domain_suggestions", "route_reviews", "credential_inventory", "finding_checks", "finding_retests", "finding_reopen_events", "task_execution_policy"}

func taskArchiveExtensionQueries(taskID, explorationID int64) []taskArchiveTableQuery {
	return []taskArchiveTableQuery{
		{"recon_scope_suggestions", `SELECT * FROM recon_scope_suggestions WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"related_domain_suggestions", `SELECT * FROM related_domain_suggestions WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"route_reviews", `SELECT * FROM route_reviews WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		// Copy ciphertext without passing through any secret-opening API.
		{"credential_inventory", `SELECT * FROM credential_inventory WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"finding_reopen_events", `SELECT * FROM finding_reopen_events WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"finding_checks", `SELECT c.* FROM finding_checks c JOIN findings f ON f.id=c.finding_id WHERE f.task_id=$1 ORDER BY c.id`, []any{taskID}},
		{"finding_retests", `SELECT c.* FROM finding_retests c JOIN findings f ON f.id=c.finding_id WHERE f.task_id=$1 ORDER BY c.id`, []any{taskID}},
		{"task_execution_policy", `SELECT * FROM task_execution_policy WHERE task_id=$1 ORDER BY id`, []any{taskID}},
		{"asset_honeypot_signals", `SELECT s.* FROM asset_honeypot_signals s WHERE s.asset_id IN (` + archiveAssetIDsQuery() + `) ORDER BY s.asset_id,s.source`, []any{taskID, explorationID}},
	}
}

func compactTaskArchiveExtensions(tx *sql.Tx, taskID int64) error {
	for _, query := range []string{
		`DELETE FROM finding_reopen_events WHERE task_id=$1`,
		`DELETE FROM finding_checks c USING findings f WHERE c.finding_id=f.id AND f.task_id=$1`,
		`DELETE FROM finding_retests c USING findings f WHERE c.finding_id=f.id AND f.task_id=$1`,
		`DELETE FROM credential_inventory WHERE task_id=$1`,
		`DELETE FROM recon_scope_suggestions WHERE task_id=$1`,
		`DELETE FROM related_domain_suggestions WHERE task_id=$1`,
		`DELETE FROM route_reviews WHERE task_id=$1`,
		`DELETE FROM task_execution_policy WHERE task_id=$1`,
	} {
		if _, err := tx.Exec(query, taskID); err != nil {
			return fmt.Errorf("compact task extensions: %w", err)
		}
	}
	return nil
}

// The graph and finding IDs are reserved by the archived task stub and restored
// exactly. Assets may instead resolve to an existing natural-key row. Never
// rewrite immutable verification snapshots: their IDs describe the evidence at
// capture time. The original manifest and warnings preserve any changed links.
func restoreTaskArchiveExtensions(tx *sql.Tx, snapshot *TaskArchiveSnapshot, assetMap map[int64]int64) ([]string, error) {
	decoded, err := decodeTaskArchiveExtensions(snapshot)
	if err != nil {
		return nil, err
	}
	nodes, err := archiveOwnedIDSet(snapshot.Tables["exploration_nodes"], "exploration_id", snapshot.ExplorationID)
	if err != nil {
		return nil, err
	}
	findings, err := archiveOwnedIDSet(snapshot.Tables["findings"], "task_id", snapshot.TaskID)
	if err != nil {
		return nil, err
	}
	warnings := []string{}
	for _, table := range taskArchiveExtensionTables {
		rows := decoded[table]
		if len(rows) == 0 {
			continue
		}
		// Inserts in other tasks cannot race the sequence repair below.
		if _, err := tx.Exec(`LOCK TABLE ` + table + ` IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return nil, err
		}
		for _, row := range rows {
			id, _ := jsonInt64(row["id"])
			switch table {
			case "recon_scope_suggestions":
				if err := requireArchiveExtensionTask(row, snapshot.TaskID); err != nil {
					return nil, err
				}
				if warning, err := restoreArchiveSessionSource(tx, table, row, snapshot.TaskID); err != nil {
					return nil, err
				} else if warning != "" {
					warnings = append(warnings, warning)
				}
			case "related_domain_suggestions":
				if err := requireArchiveExtensionTask(row, snapshot.TaskID); err != nil {
					return nil, err
				}
				if raw, ok := row["source_node_ids"].([]any); ok {
					kept := make([]any, 0, len(raw))
					for _, value := range raw {
						if old, ok := jsonInt64(value); ok && nodes[old] {
							kept = append(kept, value)
						}
					}
					row["source_node_ids"] = kept
				}
			case "route_reviews":
				if err := requireArchiveExtensionTask(row, snapshot.TaskID); err != nil {
					return nil, err
				}
				if source, ok := jsonInt64(row["source_node_id"]); !ok || !nodes[source] {
					return nil, errors.New("archived route review source fact crosses task ownership")
				}
				if hypothesis, ok := jsonInt64(row["hypothesis_id"]); ok && hypothesis > 0 && !nodes[hypothesis] {
					row["hypothesis_id"] = nil
					warnings = append(warnings, fmt.Sprintf("route_reviews %d references a hypothesis outside the restored task graph; link cleared", id))
				}
				if conversation, ok := jsonInt64(row["reviewer_conversation_id"]); ok && conversation > 0 {
					var belongs bool
					if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_expert_conversations x JOIN conversations c ON c.id=x.conversation_id WHERE x.conversation_id=$1 AND x.task_id=$2 AND x.agent_key='recheck_arbiter' AND c.agent_key='recheck_arbiter')`, conversation, snapshot.TaskID).Scan(&belongs); err != nil {
						return nil, err
					}
					if !belongs {
						row["reviewer_conversation_id"] = nil
						warnings = append(warnings, fmt.Sprintf("route_reviews %d reviewer conversation unavailable; link cleared", id))
					}
				}
			case "finding_reopen_events":
				if err := requireArchiveExtensionTask(row, snapshot.TaskID); err != nil {
					return nil, err
				}
				if fact, ok := jsonInt64(row["source_node_id"]); !ok || !nodes[fact] {
					return nil, errors.New("archived reopen evidence crosses task ownership")
				}
				finding, ok := jsonInt64(row["finding_id"])
				if !ok || !findings[finding] {
					return nil, errors.New("archived reopen finding crosses task ownership")
				}
				if check, ok := jsonInt64(row["check_id"]); ok && check > 0 {
					var valid bool
					if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_checks WHERE id=$1 AND finding_id=$2)`, check, finding).Scan(&valid); err != nil {
						return nil, err
					}
					if !valid {
						row["check_id"] = nil
					}
				}
			case "credential_inventory":
				if err := requireArchiveExtensionTask(row, snapshot.TaskID); err != nil {
					return nil, err
				}
				if source, ok := jsonInt64(row["source_task_id"]); !ok || source != snapshot.TaskID {
					return nil, errors.New("archived credential source crosses task ownership")
				}
				if secret, ok := row["secret"].(string); !ok || secret == "" {
					return nil, errors.New("archived credential ciphertext is missing")
				}
				if old, ok := jsonInt64(row["source_host_asset_id"]); ok && old > 0 {
					if replacement, exists := assetMap[old]; exists {
						row["source_host_asset_id"] = replacement
						if replacement != old {
							warnings = append(warnings, fmt.Sprintf("credential_inventory %d source_host_asset_id %d remapped to %d; original provenance remains in the manifest", id, old, replacement))
						}
					} else {
						row["source_host_asset_id"] = nil
						warnings = append(warnings, fmt.Sprintf("credential_inventory %d source_host_asset_id %d was not restored; link cleared, original provenance remains in the manifest", id, old))
					}
				}
				if old, ok := jsonInt64(row["source_intent_id"]); ok && old > 0 && !nodes[old] {
					row["source_intent_id"] = nil
					warnings = append(warnings, fmt.Sprintf("credential_inventory %d source_intent_id %d was not restored in this task; link cleared, original provenance remains in the manifest", id, old))
				}
				if warning, err := restoreArchiveSessionSource(tx, table, row, snapshot.TaskID); err != nil {
					return nil, err
				} else if warning != "" {
					warnings = append(warnings, warning)
				}
			case "finding_checks", "finding_retests":
				findingID, _ := jsonInt64(row["finding_id"])
				if !findings[findingID] {
					return nil, fmt.Errorf("archived %s crosses task ownership", table)
				}
				if old, ok := jsonInt64(row["conversation_id"]); ok && old > 0 {
					var exists bool
					if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM conversations c WHERE c.id=$1 AND (
EXISTS(SELECT 1 FROM task_expert_conversations related WHERE related.conversation_id=c.id AND related.task_id=$2)
OR ($3='finding_retests' AND c.agent_key='retester')))`, old, snapshot.TaskID, table).Scan(&exists); err != nil {
						return nil, err
					}
					if !exists {
						row["conversation_id"] = nil
						warnings = append(warnings, fmt.Sprintf("%s %d conversation_id %d is unavailable in this task; link cleared, original provenance remains in the manifest", table, id, old))
					}
				}
				if sealArchivedFindingCheck(row, time.Now().UTC()) {
					warnings = append(warnings, fmt.Sprintf("%s %d was active when archived; restored as stopped without resuming or applying a result", table, id))
				}
				warnings = append(warnings, archivedCheckAssetWarnings(table, row, assetMap)...)
			case "task_execution_policy":
				if err := requireArchiveExtensionTask(row, snapshot.TaskID); err != nil {
					return nil, err
				}
				mode, _ := row["exposure_mode"].(string)
				if !ValidExposureMode(mode) {
					return nil, errors.New("archived task execution policy has an invalid exposure mode")
				}
			}
		}
		raw, err := json.Marshal(rows)
		if err != nil {
			return nil, err
		}
		if err := insertArchiveRows(tx, table, raw); err != nil {
			return nil, fmt.Errorf("restore %s: %w", table, err)
		}
		if _, err := tx.Exec(`SELECT setval(pg_get_serial_sequence('` + table + `','id'),GREATEST(COALESCE((SELECT max(id) FROM ` + table + `),0),nextval(pg_get_serial_sequence('` + table + `','id')),1),true)`); err != nil {
			return nil, err
		}
	}
	honeypotWarnings, err := restoreArchiveHoneypotSignals(tx, snapshot, assetMap)
	if err != nil {
		return nil, err
	}
	return append(warnings, honeypotWarnings...), nil
}

func archivedCheckAssetWarnings(table string, row map[string]any, assetMap map[int64]int64) []string {
	id, _ := jsonInt64(row["id"])
	snapshot, _ := row["snapshot"].(map[string]any)
	finding, _ := snapshot["finding"].(map[string]any)
	refs, _ := finding["asset_ids"].([]any)
	seen := map[int64]bool{}
	for _, value := range refs {
		if old, ok := jsonInt64(value); ok {
			seen[old] = true
		}
	}
	assets, _ := snapshot["assets"].([]any)
	for _, value := range assets {
		if asset, ok := value.(map[string]any); ok {
			if old, ok := jsonInt64(asset["id"]); ok {
				seen[old] = true
			}
		}
	}
	ids := []int64{}
	for old := range seen {
		if current, exists := assetMap[old]; exists && old != current {
			ids = append(ids, old)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	warnings := []string{}
	for _, old := range ids {
		warnings = append(warnings, fmt.Sprintf("%s %d retains its immutable evidence snapshot; archived asset %d is now asset %d", table, id, old, assetMap[old]))
	}
	return warnings
}

func decodeTaskArchiveExtensions(snapshot *TaskArchiveSnapshot) (map[string][]map[string]any, error) {
	if _, err := decodeArchivedHoneypotSignals(snapshot); err != nil {
		return nil, err
	}
	decoded := map[string][]map[string]any{}
	for _, table := range taskArchiveExtensionTables {
		raw, present := snapshot.Tables[table]
		if !present && snapshot.FormatVersion < 8 && (table == "related_domain_suggestions" || table == "route_reviews" || table == "finding_reopen_events") {
			raw = json.RawMessage(`[]`)
			present = true
		}
		if !present && snapshot.FormatVersion < 9 && table == "task_execution_policy" {
			raw = json.RawMessage(`[]`)
			present = true
		}
		if snapshot.FormatVersion >= 6 && !present {
			return nil, fmt.Errorf("archive missing %s", table)
		}
		rows, err := decodeArchiveRows(raw)
		if err != nil {
			return nil, fmt.Errorf("decode archived %s: %w", table, err)
		}
		if count, present := snapshot.DataCounts[table]; present && count != int64(len(rows)) {
			return nil, fmt.Errorf("archive %s row count does not match manifest", table)
		}
		seen := map[int64]bool{}
		for _, row := range rows {
			id, ok := jsonInt64(row["id"])
			if !ok || id <= 0 || seen[id] {
				return nil, fmt.Errorf("archive %s has invalid or duplicate id", table)
			}
			seen[id] = true
		}
		decoded[table] = rows
	}
	return decoded, nil
}

// Honeypot rows belong to assets and have a composite key, unlike the task
// extension tables above. Shared assets remain hot during compaction; their
// current assessments must never be overwritten by an older archived task.
type archivedHoneypotSignal struct {
	AssetID    int64                  `json:"asset_id"`
	Source     string                 `json:"source"`
	Score      float64                `json:"score"`
	Assessment honeydetect.Assessment `json:"assessment"`
	UpdatedAt  time.Time              `json:"updated_at"`
}

func decodeArchivedHoneypotSignals(snapshot *TaskArchiveSnapshot) ([]archivedHoneypotSignal, error) {
	raw, present := snapshot.Tables["asset_honeypot_signals"]
	if !present {
		if snapshot.FormatVersion >= 7 {
			return nil, errors.New("archive missing asset_honeypot_signals")
		}
		return nil, nil
	}
	var rows []archivedHoneypotSignal
	decoder := json.NewDecoder(bytes.NewReader(raw))
	// This projection cannot import a raw body, banner or certificate hidden in
	// an assessment. Only the classification/provenance schema is portable.
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&rows); err != nil {
		return nil, fmt.Errorf("decode archived asset_honeypot_signals: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid archived asset_honeypot_signals document")
	}
	if count, ok := snapshot.DataCounts["asset_honeypot_signals"]; ok && count != int64(len(rows)) {
		return nil, errors.New("archive asset_honeypot_signals row count does not match manifest")
	}
	seen := map[string]bool{}
	for _, row := range rows {
		key := fmt.Sprintf("%d:%s", row.AssetID, row.Source)
		a := row.Assessment
		encoded, err := json.Marshal(a)
		if row.AssetID <= 0 || seen[key] || (row.Source != "agent_reported" && row.Source != "http_enrichment") || row.UpdatedAt.IsZero() ||
			math.IsNaN(row.Score) || math.IsInf(row.Score, 0) || row.Score < 0 || row.Score > 1 || row.Score != a.Score || len(a.Matches) > 256 ||
			(a.Status != "unknown" && a.Status != "no_signature_match" && a.Status != "suspected") || ((a.Score > 0) != (a.Status == "suspected")) || ((len(a.Matches) > 0) != (a.Score > 0)) || err != nil || len(encoded) > 64<<10 {
			return nil, errors.New("invalid or duplicate archived asset_honeypot_signals row")
		}
		seen[key] = true
	}
	return rows, nil
}

func restoreArchiveHoneypotSignals(tx *sql.Tx, snapshot *TaskArchiveSnapshot, assetMap map[int64]int64) ([]string, error) {
	rows, err := decodeArchivedHoneypotSignals(snapshot)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	assets, err := decodeArchiveRows(snapshot.Tables["assets"])
	if err != nil {
		return nil, err
	}
	services := map[int64]bool{}
	for _, asset := range assets {
		id, _ := jsonInt64(asset["id"])
		services[id] = asset["type"] == "service"
	}
	warnings := []string{}
	for _, row := range rows {
		assetID := assetMap[row.AssetID]
		if !services[row.AssetID] || assetID <= 0 {
			return nil, errors.New("archived honeypot signal references an unavailable task service")
		}
		raw, err := json.Marshal(row.Assessment)
		if err != nil {
			return nil, err
		}
		res, err := tx.Exec(`INSERT INTO asset_honeypot_signals(asset_id,source,score,assessment,updated_at)
SELECT id,$2,$3,$4::jsonb,$5 FROM assets WHERE id=$1 AND type='service'
ON CONFLICT(asset_id,source) DO NOTHING`, assetID, row.Source, row.Score, string(raw), row.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("restore honeypot signal: %w", err)
		}
		count, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if count == 0 {
			var same bool
			if err := tx.QueryRow(`SELECT assessment=$3::jsonb AND updated_at=$4 FROM asset_honeypot_signals WHERE asset_id=$1 AND source=$2`, assetID, row.Source, string(raw), row.UpdatedAt).Scan(&same); err != nil {
				return nil, fmt.Errorf("restore honeypot signal service: %w", err)
			}
			if !same {
				warnings = append(warnings, fmt.Sprintf("asset_honeypot_signals asset %d source %s retains the current assessment; archived assessment remains in the manifest", assetID, row.Source))
			}
		}
		if row.AssetID != assetID {
			warnings = append(warnings, fmt.Sprintf("asset_honeypot_signals asset %d remapped to %d; original provenance remains in the manifest", row.AssetID, assetID))
		}
	}
	return warnings, nil
}

func archiveOwnedIDSet(raw json.RawMessage, ownerColumn string, ownerID int64) (map[int64]bool, error) {
	rows, err := decodeArchiveRows(raw)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for _, row := range rows {
		id, ok := jsonInt64(row["id"])
		owner, own := jsonInt64(row[ownerColumn])
		if !ok || id <= 0 || !own || owner != ownerID || ids[id] {
			return nil, errors.New("archived extension reference crosses task ownership")
		}
		ids[id] = true
	}
	return ids, nil
}

func requireArchiveExtensionTask(row map[string]any, taskID int64) error {
	if owner, ok := jsonInt64(row["task_id"]); !ok || owner != taskID {
		return errors.New("archived extension row crosses task ownership")
	}
	return nil
}

func restoreArchiveSessionSource(tx *sql.Tx, table string, row map[string]any, taskID int64) (string, error) {
	id, ok := jsonInt64(row["source_session_id"])
	if !ok || id <= 0 {
		return "", nil
	}
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions s WHERE s.id=$1 AND
(s.created_by_task IS NULL OR s.created_by_task=$2 OR EXISTS(
 SELECT 1 FROM task_session_bindings b WHERE b.session_id=s.id AND b.task_id=$2)))`, id, taskID).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return "", nil
	}
	row["source_session_id"] = nil
	rowID, _ := jsonInt64(row["id"])
	return fmt.Sprintf("%s %d source_session_id %d is unavailable in this task; link cleared, original provenance remains in the manifest; no session authorization was restored", table, rowID, id), nil
}

func sealArchivedFindingCheck(row map[string]any, at time.Time) bool {
	status, _ := row["status"].(string)
	if status != "pending" && status != "running" {
		return false
	}
	row["status"] = "stopped"
	if row["finished_at"] == nil {
		row["finished_at"] = at.Format(time.RFC3339Nano)
	}
	message := "archived verification was not resumed on restore"
	if previous, _ := row["error"].(string); strings.TrimSpace(previous) != "" {
		message = previous + "; " + message
	}
	row["error"] = message
	return true
}
