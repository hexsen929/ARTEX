package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hexsen929/openai/docrefs"
)

func restoreReferenceArchive(tx *sql.Tx, snapshot *TaskArchiveSnapshot) error {
	if snapshot.FormatVersion < 4 {
		if raw, exists := snapshot.Tables["reference_docs"]; exists && strings.TrimSpace(string(raw)) != "[]" && strings.TrimSpace(string(raw)) != "null" {
			return errors.New("legacy archive cannot contain reference documents")
		}
		return nil
	}
	raw, exists := snapshot.Tables["reference_docs"]
	if !exists {
		return errors.New("archive missing reference documents")
	}
	if len(raw) > 100<<20 {
		return docrefs.ErrQuota
	}
	rows, err := decodeArchiveRows(raw)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(7337741041)`); err != nil {
		return err
	}
	var count, size, chunks int
	if err = tx.QueryRow(`SELECT count(*),COALESCE(sum(octet_length(content)),0),COALESCE(sum(chunks),0) FROM reference_docs`).Scan(&count, &size, &chunks); err != nil {
		return err
	}
	for _, row := range rows {
		id, idOK := jsonInt64(row["id"])
		version, versionOK := jsonInt64(row["version"])
		if !idOK || id <= 0 || !versionOK || version <= 0 {
			return docrefs.ErrInput
		}
		task, ok := jsonInt64(row["task_id"])
		if !ok || task != snapshot.TaskID {
			return errors.New("archived document crosses task ownership")
		}
		content, _ := row["content"].(string)
		title, _ := row["title"].(string)
		category, _ := row["category"].(string)
		filename, _ := row["file_name"].(string)
		doc := docrefs.Document{TaskID: task, Title: title, Category: category, Content: content, FileName: filename}
		if err := doc.Validate(); err != nil {
			return err
		}
		parts, err := docrefs.Chunk(content)
		if err != nil {
			return err
		}
		count++
		size += len(content)
		chunks += len(parts)
		row["indexed_epoch"] = 0
		row["chunks"] = len(parts)
	}
	if count > docrefs.MaxDocuments || size > docrefs.MaxLibraryBytes || chunks > docrefs.MaxLibraryChunks {
		return docrefs.ErrQuota
	}
	encoded, _ := json.Marshal(rows)
	if err = insertArchiveRows(tx, "reference_docs", encoded); err != nil {
		return err
	}
	// Derive chunks from the saved bounded text; never trust imported embeddings
	// or chunk rows to point at another task's document.
	for _, row := range rows {
		id, ok := jsonInt64(row["id"])
		if !ok {
			return docrefs.ErrInput
		}
		parts, _ := docrefs.Chunk(row["content"].(string))
		for i, text := range parts {
			if _, err = tx.Exec(`INSERT INTO reference_chunks(doc_id,chunk_index,content) VALUES($1,$2,$3)`, id, i, text); err != nil {
				return err
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	_, err = tx.Exec(`SELECT setval(pg_get_serial_sequence('reference_docs','id'),GREATEST(COALESCE((SELECT max(id) FROM reference_docs),0),nextval(pg_get_serial_sequence('reference_docs','id')),1),true)`)
	return err
}
