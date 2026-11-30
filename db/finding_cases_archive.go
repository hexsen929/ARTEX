package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

var findingCaseArchiveTables = []string{"finding_cases", "finding_case_members", "finding_case_events", "finding_case_suggestions", "finding_case_suggestion_members", "finding_case_blocks"}

func restoreFindingCasesTx(tx *sql.Tx, snapshot *TaskArchiveSnapshot) error {
	if snapshot.FormatVersion < 5 {
		for _, table := range findingCaseArchiveTables {
			if rawRowCount(snapshot.Tables[table]) > 0 {
				return errors.New("legacy archive cannot contain finding cases")
			}
		}
		return nil
	}
	decoded := map[string][]map[string]any{}
	for _, table := range findingCaseArchiveTables {
		raw, exists := snapshot.Tables[table]
		if !exists {
			return fmt.Errorf("archive missing %s", table)
		}
		rows, err := decodeArchiveRows(raw)
		if err != nil {
			return err
		}
		decoded[table] = rows
	}
	findings := map[int64]bool{}
	rows, err := decodeArchiveRows(snapshot.Tables["findings"])
	if err != nil {
		return err
	}
	for _, row := range rows {
		id, ok := jsonInt64(row["id"])
		task, owned := jsonInt64(row["task_id"])
		if !ok || id <= 0 || !owned || task != snapshot.TaskID {
			return errors.New("archived finding crosses task ownership")
		}
		findings[id] = true
		if raw, exists := row["reproduction"]; exists && raw != nil {
			data, err := json.Marshal(raw)
			if err != nil {
				return err
			}
			var reproduction Reproduction
			if json.Unmarshal(data, &reproduction) != nil || reproduction.Validate() != nil {
				return ErrReproduction
			}
		}
	}
	cases := map[int64]bool{}
	for _, row := range decoded["finding_cases"] {
		id, ok := jsonInt64(row["id"])
		task, owned := jsonInt64(row["task_id"])
		origin, originOK := jsonInt64(row["origin_task_id"])
		if !ok || id <= 0 || cases[id] || !owned || task != snapshot.TaskID || !originOK || origin != snapshot.TaskID {
			return errors.New("archived case crosses task ownership")
		}
		cases[id] = true
	}
	members := map[int64]bool{}
	for _, row := range decoded["finding_case_members"] {
		fid, _ := jsonInt64(row["finding_id"])
		cid, _ := jsonInt64(row["case_id"])
		if !findings[fid] || !cases[cid] || members[fid] {
			return errors.New("archived case member crosses task ownership")
		}
		members[fid] = true
	}
	for _, row := range decoded["finding_case_events"] {
		cid, _ := jsonInt64(row["case_id"])
		if !cases[cid] {
			return errors.New("archived case event crosses task ownership")
		}
		refs, ok := row["finding_ids"].([]any)
		if !ok {
			return errors.New("invalid archived case event references")
		}
		// Historical events may reference a deleted original finding. They are
		// audit text, not links granting access to an unrelated live finding.
		for _, value := range refs {
			if id, ok := jsonInt64(value); !ok || id <= 0 {
				return errors.New("invalid archived case event finding ID")
			}
		}
	}
	suggestions := map[int64]bool{}
	for _, row := range decoded["finding_case_suggestions"] {
		id, ok := jsonInt64(row["id"])
		task, owned := jsonInt64(row["task_id"])
		left, _ := jsonInt64(row["left_id"])
		right, _ := jsonInt64(row["right_id"])
		if !ok || id <= 0 || suggestions[id] || !owned || task != snapshot.TaskID || !findings[left] || !findings[right] {
			return errors.New("archived suggestion crosses task ownership")
		}
		suggestions[id] = true
	}
	for _, row := range decoded["finding_case_suggestion_members"] {
		sid, _ := jsonInt64(row["suggestion_id"])
		fid, _ := jsonInt64(row["finding_id"])
		if !suggestions[sid] || !findings[fid] {
			return errors.New("archived suggestion member crosses task ownership")
		}
	}
	for _, row := range decoded["finding_case_blocks"] {
		left, _ := jsonInt64(row["left_id"])
		right, _ := jsonInt64(row["right_id"])
		if !findings[left] || !findings[right] {
			return errors.New("archived human veto crosses task ownership")
		}
	}
	for _, table := range findingCaseArchiveTables {
		if err := insertArchiveRows(tx, table, snapshot.Tables[table]); err != nil {
			return fmt.Errorf("restore %s: %w", table, err)
		}
	}
	// IDs remain reserved across compaction, and restoration never moves a
	// sequence backwards when other live tasks have created new cases/events.
	for _, table := range []string{"finding_cases", "finding_case_events", "finding_case_suggestions"} {
		if len(decoded[table]) == 0 {
			continue
		}
		_, err := tx.Exec(`SELECT setval(pg_get_serial_sequence('` + table + `','id'),GREATEST(COALESCE((SELECT max(id) FROM ` + table + `),0),nextval(pg_get_serial_sequence('` + table + `','id')),1),true)`)
		if err != nil {
			return err
		}
	}
	// Once traffic snapshots are restored, validate every structured reference
	// against the finding's own bindings without bumping any evidence version.
	for _, row := range rows {
		raw, exists := row["reproduction"]
		if !exists || raw == nil {
			continue
		}
		data, _ := json.Marshal(raw)
		var reproduction Reproduction
		_ = json.Unmarshal(data, &reproduction)
		fid, _ := jsonInt64(row["id"])
		for _, step := range reproduction.Steps {
			for _, ref := range step.TrafficIDs {
				var bound bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_traffic_bindings b JOIN traffic_evidence_snapshots s ON s.id=b.snapshot_id WHERE b.finding_id=$1 AND s.source_traffic_id=$2)`, fid, ref).Scan(&bound); err != nil {
					return err
				}
				if !bound {
					return ErrReproduction
				}
			}
		}
	}
	return nil
}
