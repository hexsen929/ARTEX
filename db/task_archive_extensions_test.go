package db

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/honeydetect"
)

func TestTaskArchiveExtensionCompatibilityAndManifestValidation(t *testing.T) {
	for version := 1; version <= 5; version++ {
		if _, err := decodeTaskArchiveExtensions(&TaskArchiveSnapshot{FormatVersion: version}); err != nil {
			t.Fatalf("legacy format %d: %v", version, err)
		}
		if warnings, err := restoreTaskArchiveExtensions(nil, &TaskArchiveSnapshot{FormatVersion: version}, nil); err != nil || len(warnings) != 0 {
			t.Fatalf("legacy format %d attempted extension restoration: warnings=%v err=%v", version, warnings, err)
		}
	}
	base := func() *TaskArchiveSnapshot {
		return &TaskArchiveSnapshot{FormatVersion: TaskArchiveFormatVersion, Tables: map[string]json.RawMessage{
			"recon_scope_suggestions": json.RawMessage(`[]`), "credential_inventory": json.RawMessage(`[]`), "finding_checks": json.RawMessage(`[]`), "finding_retests": json.RawMessage(`[]`),
			"asset_honeypot_signals": json.RawMessage(`[]`), "related_domain_suggestions": json.RawMessage(`[]`), "route_reviews": json.RawMessage(`[]`), "finding_reopen_events": json.RawMessage(`[]`),
			"task_execution_policy": json.RawMessage(`[]`),
		}}
	}
	if _, err := decodeTaskArchiveExtensions(base()); err != nil {
		t.Fatal(err)
	}
	for _, table := range taskArchiveExtensionTables {
		s := base()
		delete(s.Tables, table)
		if _, err := decodeTaskArchiveExtensions(s); err == nil {
			t.Fatalf("missing %s accepted", table)
		}
		s = base()
		s.Tables[table] = json.RawMessage(`[{"id":1},{"id":1}]`)
		if _, err := decodeTaskArchiveExtensions(s); err == nil {
			t.Fatalf("duplicate %s ids accepted", table)
		}
		s = base()
		s.Tables[table] = json.RawMessage(`[{"id":1}]`)
		s.DataCounts = map[string]int64{table: 2}
		if _, err := decodeTaskArchiveExtensions(s); err == nil {
			t.Fatalf("incorrect %s count accepted", table)
		}
	}
	legacy := base()
	legacy.FormatVersion = 7
	delete(legacy.Tables, "related_domain_suggestions")
	delete(legacy.Tables, "route_reviews")
	delete(legacy.Tables, "finding_reopen_events")
	if _, err := decodeTaskArchiveExtensions(legacy); err != nil {
		t.Fatalf("v7 without V0.5 extensions: %v", err)
	}
	legacy.FormatVersion = 6
	delete(legacy.Tables, "asset_honeypot_signals")
	if _, err := decodeTaskArchiveExtensions(legacy); err != nil {
		t.Fatalf("v6 without honeypot assessments: %v", err)
	}
	legacy.FormatVersion = 7
	if _, err := decodeTaskArchiveExtensions(legacy); err == nil {
		t.Fatal("v7 missing honeypot assessments accepted")
	}
	legacy = base()
	legacy.FormatVersion = 8
	delete(legacy.Tables, "task_execution_policy")
	if _, err := decodeTaskArchiveExtensions(legacy); err != nil {
		t.Fatalf("v8 without task execution policy: %v", err)
	}
	for _, raw := range []string{
		`[{"asset_id":1,"source":"agent_reported","score":0,"assessment":{"status":"unknown","body":"must not travel"},"updated_at":"2026-12-03T00:00:00Z"}]`,
		`[{"asset_id":1,"source":"agent_reported","score":0,"assessment":{"status":"unknown"},"updated_at":"2026-12-03T00:00:00Z"},{"asset_id":1,"source":"agent_reported","score":0,"assessment":{"status":"unknown"},"updated_at":"2026-12-03T00:00:00Z"}]`,
	} {
		s := base()
		s.Tables["asset_honeypot_signals"] = json.RawMessage(raw)
		if _, err := decodeTaskArchiveExtensions(s); err == nil {
			t.Fatal("unsafe or duplicate honeypot assessment accepted")
		}
	}
}

func TestArchivedFindingCheckSealsOnlyActiveRunsAndKeepsImmutableEvidence(t *testing.T) {
	at := time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC)
	for _, status := range []string{"pending", "running", "completed", "failed", "stopped"} {
		evidence := map[string]any{"finding": map[string]any{"id": json.Number("91"), "node_id": json.Number("71"), "asset_ids": []any{json.Number("51")}, "evidence": "synthetic immutable evidence"}}
		row := map[string]any{"id": json.Number("4"), "status": status, "snapshot": evidence, "source_fingerprint": "original-fingerprint", "verdict": "verified", "applied": true, "error": "previous history"}
		before, _ := json.Marshal(evidence)
		active := status == "pending" || status == "running"
		if sealed := sealArchivedFindingCheck(row, at); sealed != active {
			t.Fatalf("%s sealed=%v", status, sealed)
		}
		after, _ := json.Marshal(row["snapshot"])
		if string(before) != string(after) || row["source_fingerprint"] != "original-fingerprint" || row["applied"] != true || row["verdict"] != "verified" {
			t.Fatalf("%s changed historical evidence: %+v", status, row)
		}
		if active {
			if row["status"] != "stopped" || row["finished_at"] != at.Format(time.RFC3339Nano) || !strings.Contains(row["error"].(string), "previous history") {
				t.Fatalf("active check not sealed: %+v", row)
			}
		} else if row["status"] != status || row["finished_at"] != nil || row["error"] != "previous history" {
			t.Fatalf("sealed history changed: %+v", row)
		}
	}
}

func TestTaskArchiveExtensionReferencesAreOwnedAndEvidenceWarningsAreBounded(t *testing.T) {
	if _, err := archiveOwnedIDSet(json.RawMessage(`[{"id":7,"exploration_id":8}]`), "exploration_id", 9); err == nil {
		t.Fatal("foreign graph node accepted")
	}
	if err := requireArchiveExtensionTask(map[string]any{"task_id": json.Number("9")}, 8); err == nil {
		t.Fatal("foreign task accepted")
	}
	row := map[string]any{"id": json.Number("3"), "snapshot": map[string]any{
		"finding": map[string]any{"asset_ids": []any{json.Number("7")}},
		"assets":  []any{map[string]any{"id": json.Number("7")}},
	}}
	warnings := archivedCheckAssetWarnings("finding_checks", row, map[int64]int64{7: 70, 8: 80})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "asset 7 is now asset 70") || strings.Contains(warnings[0], "80") {
		t.Fatalf("unrelated/duplicate evidence remaps: %v", warnings)
	}
}

func TestTaskArchiveExtensionsDatabaseRoundTripPreservesCiphertextAndProvenance(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	if err := d.EnsureLLMRecordsTable(); err != nil {
		t.Fatal(err)
	}
	if err := d.EnsureLLMUsageTable(); err != nil {
		t.Fatal(err)
	}
	task, err := d.CreateTaskWithOptions("archive extension fixture", "synthetic extension history", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := d.CreateTaskWithOptions("archive extension unrelated fixture", "independent task", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	agentKey := fmt.Sprintf("archive_check_%d", task.ID)
	var sessionID, conversationID, retainedRetestConversation, restoredAssetID int64
	var assetID int64
	var serviceID, restoredServiceID int64
	defer func() {
		_, _ = d.Exec(`DELETE FROM credential_inventory WHERE task_id IN ($1,$2)`, task.ID, other.ID)
		_, _ = d.Exec(`DELETE FROM recon_scope_suggestions WHERE task_id IN ($1,$2)`, task.ID, other.ID)
		_, _ = d.Exec(`DELETE FROM finding_checks WHERE finding_id IN (SELECT id FROM findings WHERE task_id IN ($1,$2))`, task.ID, other.ID)
		_, _ = d.Exec(`DELETE FROM finding_retests WHERE finding_id IN (SELECT id FROM findings WHERE task_id IN ($1,$2))`, task.ID, other.ID)
		_, _ = d.Exec(`DELETE FROM task_archives WHERE task_id IN ($1,$2)`, task.ID, other.ID)
		_ = d.DeleteTask(task.ID)
		_ = d.DeleteTask(other.ID)
		_, _ = d.Exec(`DELETE FROM conversations WHERE id IN ($1,$2)`, conversationID, retainedRetestConversation)
		_, _ = d.Exec(`DELETE FROM agents WHERE key=$1`, agentKey)
		_, _ = d.Exec(`DELETE FROM sessions WHERE id=$1`, sessionID)
		_, _ = d.Exec(`DELETE FROM assets WHERE id IN ($1,$2,$3,$4)`, assetID, restoredAssetID, serviceID, restoredServiceID)
	}()
	if err := d.SetPaused(task.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SetTaskExposureMode(t.Context(), task.ID, "require_proxy"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO agents(key,name,role) VALUES($1,'Synthetic archive verifier','assistant')`, agentKey); err != nil {
		t.Fatal(err)
	}
	domain := fmt.Sprintf("archive-extension-%d.example", task.ID)
	assetID, err = d.Assets().UpsertRootDomain(UpsertRootDomainReq{Domain: domain, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	serviceURL := fmt.Sprintf("https://archive-signal-%d.invalid/", task.ID)
	serviceID, err = d.Assets().UpsertHTTPService(UpsertHTTPServiceReq{URL: serviceURL, TaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	body := "My Resource/ PRIVATE_SYNTHETIC_ARCHIVE_BODY"
	assessment := honeydetect.Evaluate(honeydetect.ServiceView{Body: &body})
	for _, source := range []string{"agent_reported", "http_enrichment"} {
		if err := d.Assets().SaveHoneypotAssessment(t.Context(), serviceID, source, assessment); err != nil {
			t.Fatal(err)
		}
	}
	nodeID, err := d.Exploration(task.ExplorationID).AddIntent(map[string]any{"summary": "synthetic archived source"}, 1, []int64{assetID}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	findingID, err := d.AddFinding(task.ID, nodeID, "archive-extension", "synthetic finding", SeverityLow, "summary", "evidence", "worker", []int64{assetID})
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err = NewSessionStore(d, []byte("synthetic-archive-session-key")).Create(t.Context(), &SessionRecord{Kind: "http_php", URL: "http://192.0.2.77/session-fixture", Secret: json.RawMessage(`{"fixture":true}`), Status: SessionAlive, CreatedByTask: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO conversations(agent_key,title) VALUES($1,'synthetic archived verification') RETURNING id`, agentKey).Scan(&conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO task_expert_conversations(conversation_id,task_id,agent_key) VALUES($1,$2,$3)`, conversationID, task.ID, agentKey); err != nil {
		t.Fatal(err)
	}
	var suggestionID, credentialID, activeCheckID, sealedCheckID int64
	if err := d.QueryRow(`INSERT INTO recon_scope_suggestions(task_id,source_session_id,network,status,decided_by,decided_at)
VALUES($1,$2,'192.0.2.0/24','approved','synthetic operator',now()) RETURNING id`, task.ID, sessionID).Scan(&suggestionID); err != nil {
		t.Fatal(err)
	}
	// Deliberately opaque synthetic ciphertext. The archive code must neither
	// inspect its envelope nor require a key to copy it unchanged.
	ciphertext := "enc:v1:opaque-synthetic-ciphertext-only"
	if err := d.QueryRow(`INSERT INTO credential_inventory(task_id,kind,secret,username_present,source_task_id,source_host_asset_id,source_intent_id,source_session_id)
VALUES($1,'token',$2,true,$1,$3,$4,$5) RETURNING id`, task.ID, ciphertext, assetID, nodeID, sessionID).Scan(&credentialID); err != nil {
		t.Fatal(err)
	}
	foreignNode, err := d.Exploration(other.ExplorationID).AddIntent(map[string]any{"summary": "historical external source"}, 1, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	var externalCredentialID int64
	if err := d.QueryRow(`INSERT INTO credential_inventory(task_id,kind,secret,source_task_id,source_intent_id)
VALUES($1,'token',$2,$1,$3) RETURNING id`, task.ID, ciphertext, foreignNode).Scan(&externalCredentialID); err != nil {
		t.Fatal(err)
	}
	immutable, _ := json.Marshal(map[string]any{"finding": map[string]any{"id": findingID, "task_id": task.ID, "node_id": nodeID, "asset_ids": []int64{assetID}, "evidence": "synthetic evidence"}, "assets": []map[string]any{{"id": assetID, "domain": domain}}})
	if err := d.QueryRow(`INSERT INTO finding_checks(finding_id,kind,status,snapshot,source_fingerprint,verdict,applied,summary,evidence)
VALUES($1,'verify','completed',$2,'original-fingerprint','verified',true,'historical summary','historical evidence') RETURNING id`, findingID, string(immutable)).Scan(&sealedCheckID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO finding_checks(finding_id,kind,conversation_id,status,snapshot,source_fingerprint)
VALUES($1,'retest',$2,'running',$3,'original-fingerprint') RETURNING id`, findingID, conversationID, string(immutable)).Scan(&activeCheckID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO conversations(agent_key,title) VALUES('retester','synthetic retained retest history') RETURNING id`).Scan(&retainedRetestConversation); err != nil {
		t.Fatal(err)
	}
	var completedRetestID, activeRetestID int64
	if err := d.QueryRow(`INSERT INTO finding_retests(finding_id,conversation_id,status,verdict,notes,snapshot,summary,evidence)
VALUES($1,$2,'completed','reproduced','original retest notes',$3,'historical retest summary','historical retest proof') RETURNING id`, findingID, retainedRetestConversation, string(immutable)).Scan(&completedRetestID); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`INSERT INTO finding_retests(finding_id,conversation_id,status,snapshot)
VALUES($1,$2,'running',$3) RETURNING id`, findingID, conversationID, string(immutable)).Scan(&activeRetestID); err != nil {
		t.Fatal(err)
	}
	archive, err := d.QueueTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := d.ClaimTaskArchiveJob(t.Context())
	if err != nil || claimed == nil || claimed.ID != archive.ID {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	snapshot, err := d.SnapshotTaskArchive(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.DataCounts["recon_scope_suggestions"] != 1 || snapshot.DataCounts["credential_inventory"] != 2 || snapshot.DataCounts["finding_checks"] != 2 || snapshot.DataCounts["finding_retests"] != 2 || snapshot.DataCounts["task_execution_policy"] != 1 {
		t.Fatalf("extension snapshot counts=%v", snapshot.DataCounts)
	}
	if snapshot.DataCounts["asset_honeypot_signals"] != 2 || strings.Contains(string(snapshot.Tables["asset_honeypot_signals"]), "PRIVATE_SYNTHETIC_ARCHIVE_BODY") {
		t.Fatalf("honeypot assessments not preserved safely: count=%d", snapshot.DataCounts["asset_honeypot_signals"])
	}
	if err := d.CompleteTaskArchive(archive.ID, snapshot, "/tmp/synthetic-extension-archive.tar.zst", "synthetic-digest", 100, 50); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{
		`SELECT count(*) FROM recon_scope_suggestions WHERE task_id=$1`,
		`SELECT count(*) FROM credential_inventory WHERE task_id=$1`,
		`SELECT count(*) FROM finding_checks c JOIN findings f ON f.id=c.finding_id WHERE f.task_id=$1`,
		`SELECT count(*) FROM finding_retests c JOIN findings f ON f.id=c.finding_id WHERE f.task_id=$1`,
		`SELECT count(*) FROM task_execution_policy WHERE task_id=$1`,
	} {
		var count int
		if err := d.QueryRow(query, task.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("hot extension rows remain: %d %v", count, err)
		}
	}
	var remainingSignals int
	if err := d.QueryRow(`SELECT count(*) FROM asset_honeypot_signals WHERE asset_id=$1`, serviceID).Scan(&remainingSignals); err != nil || remainingSignals != 0 {
		t.Fatalf("exclusive service assessments not compacted: count=%d err=%v", remainingSignals, err)
	}
	// Simulate resources legitimately removed while the task was cold, and
	// another task discovering the same natural-key asset under a new id.
	if _, err := d.Exec(`DELETE FROM sessions WHERE id=$1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM conversations WHERE id=$1`, conversationID); err != nil {
		t.Fatal(err)
	}
	restoredAssetID, err = d.Assets().UpsertRootDomain(UpsertRootDomainReq{Domain: domain, TaskID: other.ID})
	if err != nil {
		t.Fatal(err)
	}
	if restoredAssetID == assetID {
		t.Fatal("fixture did not create an asset id remap")
	}
	restoredServiceID, err = d.Assets().UpsertHTTPService(UpsertHTTPServiceReq{URL: serviceURL, TaskID: other.ID})
	if err != nil || restoredServiceID == serviceID {
		t.Fatalf("service remap fixture: id=%d err=%v", restoredServiceID, err)
	}
	// Another task owns a current observation for one source. Restoring the old
	// snapshot must preserve it and recover only the missing source.
	currentAssessment := honeydetect.Evaluate(honeydetect.ServiceView{})
	if err := d.Assets().SaveHoneypotAssessment(t.Context(), restoredServiceID, "agent_reported", currentAssessment); err != nil {
		t.Fatal(err)
	}
	// Imported archives can contain reserved ids above this instance's current
	// sequence. Verify restore repairs every new module's allocator.
	highIDs := map[string]int64{}
	for _, table := range taskArchiveExtensionTables {
		rows, err := decodeArchiveRows(snapshot.Tables[table])
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			old, _ := jsonInt64(row["id"])
			row["id"] = old + 1_000_000
			if old+1_000_000 > highIDs[table] {
				highIDs[table] = old + 1_000_000
			}
		}
		snapshot.Tables[table], _ = json.Marshal(rows)
	}
	if _, err := d.QueueTaskArchiveRestore(archive.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err = d.ClaimTaskArchiveJob(t.Context())
	if err != nil || claimed == nil || claimed.State != Restoring {
		t.Fatalf("restore claim=%+v err=%v", claimed, err)
	}
	warnings, err := d.RestoreTaskArchive(archive.ID, snapshot, 0)
	if err != nil {
		t.Fatal(err)
	}
	var storedAssessment []byte
	if err := d.QueryRow(`SELECT assessment FROM asset_honeypot_signals WHERE asset_id=$1 AND source='http_enrichment'`, restoredServiceID).Scan(&storedAssessment); err != nil {
		t.Fatal(err)
	}
	var restoredAssessment honeydetect.Assessment
	if err := json.Unmarshal(storedAssessment, &restoredAssessment); err != nil || restoredAssessment.Status != assessment.Status || restoredAssessment.Score != assessment.Score {
		t.Fatalf("archived assessment lost: %+v err=%v", restoredAssessment, err)
	}
	if err := d.QueryRow(`SELECT assessment FROM asset_honeypot_signals WHERE asset_id=$1 AND source='agent_reported'`, restoredServiceID).Scan(&storedAssessment); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(storedAssessment, &restoredAssessment); err != nil || restoredAssessment.Status != currentAssessment.Status {
		t.Fatalf("current shared assessment overwritten: %+v err=%v", restoredAssessment, err)
	}
	var storedCiphertext string
	var storedAsset, storedNode int64
	var storedSession *int64
	if err := d.QueryRow(`SELECT secret,source_host_asset_id,source_intent_id,source_session_id FROM credential_inventory WHERE id=$1`, credentialID+1_000_000).Scan(&storedCiphertext, &storedAsset, &storedNode, &storedSession); err != nil {
		t.Fatal(err)
	}
	if storedCiphertext != ciphertext || storedAsset != restoredAssetID || storedNode != nodeID || storedSession != nil {
		t.Fatalf("restored credential lost provenance/ciphertext: secretEqual=%v asset=%d node=%d session=%v", storedCiphertext == ciphertext, storedAsset, storedNode, storedSession)
	}
	var clearedNode *int64
	if err := d.QueryRow(`SELECT source_intent_id FROM credential_inventory WHERE id=$1`, externalCredentialID+1_000_000).Scan(&clearedNode); err != nil || clearedNode != nil {
		t.Fatalf("foreign graph provenance not cleared: node=%v err=%v", clearedNode, err)
	}
	var suggestionStatus string
	if err := d.QueryRow(`SELECT status,source_session_id FROM recon_scope_suggestions WHERE id=$1`, suggestionID+1_000_000).Scan(&suggestionStatus, &storedSession); err != nil || suggestionStatus != "approved" || storedSession != nil {
		t.Fatalf("suggestion=%s session=%v err=%v", suggestionStatus, storedSession, err)
	}
	var status, verdict, fingerprint string
	var applied, sameSnapshot bool
	var storedConversation *int64
	if err := d.QueryRow(`SELECT status,verdict,applied,source_fingerprint,snapshot=$2::jsonb FROM finding_checks WHERE id=$1`, sealedCheckID+1_000_000, string(immutable)).Scan(&status, &verdict, &applied, &fingerprint, &sameSnapshot); err != nil {
		t.Fatal(err)
	}
	if status != "completed" || verdict != "verified" || !applied || fingerprint != "original-fingerprint" || !sameSnapshot {
		t.Fatalf("sealed check altered: status=%s verdict=%s applied=%v fingerprint=%s immutable=%v", status, verdict, applied, fingerprint, sameSnapshot)
	}
	if err := d.QueryRow(`SELECT status,conversation_id,snapshot=$2::jsonb FROM finding_checks WHERE id=$1`, activeCheckID+1_000_000, string(immutable)).Scan(&status, &storedConversation, &sameSnapshot); err != nil {
		t.Fatal(err)
	}
	if status != "stopped" || storedConversation != nil || !sameSnapshot {
		t.Fatalf("active check resumed or evidence changed: status=%s conversation=%v immutable=%v", status, storedConversation, sameSnapshot)
	}
	var notes, proof string
	if err := d.QueryRow(`SELECT status,verdict,notes,evidence,conversation_id,snapshot=$2::jsonb FROM finding_retests WHERE id=$1`, completedRetestID+1_000_000, string(immutable)).Scan(&status, &verdict, &notes, &proof, &storedConversation, &sameSnapshot); err != nil {
		t.Fatal(err)
	}
	if status != "completed" || verdict != "reproduced" || notes != "original retest notes" || proof != "historical retest proof" || storedConversation == nil || *storedConversation != retainedRetestConversation || !sameSnapshot {
		t.Fatalf("legacy retest history altered: status=%s verdict=%s notes=%s proof=%s conv=%v immutable=%v", status, verdict, notes, proof, storedConversation, sameSnapshot)
	}
	if err := d.QueryRow(`SELECT status,conversation_id,snapshot=$2::jsonb FROM finding_retests WHERE id=$1`, activeRetestID+1_000_000, string(immutable)).Scan(&status, &storedConversation, &sameSnapshot); err != nil {
		t.Fatal(err)
	}
	if status != "stopped" || storedConversation != nil || !sameSnapshot {
		t.Fatalf("legacy active retest resumed: status=%s conv=%v immutable=%v", status, storedConversation, sameSnapshot)
	}
	var restoredExposure string
	if err := d.QueryRow(`SELECT exposure_mode FROM task_execution_policy WHERE task_id=$1`, task.ID).Scan(&restoredExposure); err != nil || restoredExposure != "require_proxy" {
		t.Fatalf("restored execution policy=%q err=%v", restoredExposure, err)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "retains the current assessment") || !strings.Contains(joined, fmt.Sprintf("asset_honeypot_signals asset %d remapped to %d", serviceID, restoredServiceID)) {
		t.Fatalf("honeypot restore conflict/remap warnings missing: %v", warnings)
	}
	if !strings.Contains(joined, fmt.Sprintf("source_session_id %d", sessionID)) || !strings.Contains(joined, fmt.Sprintf("conversation_id %d", conversationID)) || !strings.Contains(joined, fmt.Sprintf("source_host_asset_id %d remapped to %d", assetID, restoredAssetID)) || !strings.Contains(joined, fmt.Sprintf("source_intent_id %d", foreignNode)) {
		t.Fatalf("provenance warnings missing: %v", warnings)
	}
	for _, table := range taskArchiveExtensionTables {
		var next int64
		if err := d.QueryRow(`SELECT nextval(pg_get_serial_sequence('` + table + `','id'))`).Scan(&next); err != nil || next <= highIDs[table] {
			t.Fatalf("%s sequence=%d max=%d err=%v", table, next, highIDs[table], err)
		}
	}
	for _, query := range []string{`SELECT count(*) FROM task_session_bindings WHERE task_id=$1`, `SELECT count(*) FROM target_pins WHERE task_id=$1`, `SELECT count(*) FROM task_scope WHERE task_id=$1`} {
		var count int
		if err := d.QueryRow(query, task.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("restore recreated authorization/scope: count=%d err=%v", count, err)
		}
	}
	// The manifest remains the immutable source even though hot links changed.
	manifestRows, err := decodeArchiveRows(snapshot.Tables["credential_inventory"])
	if err != nil {
		t.Fatal(err)
	}
	if original, _ := jsonInt64(manifestRows[0]["source_session_id"]); original != sessionID {
		t.Fatal("restore mutated source manifest")
	}
	checkRows, _ := decodeArchiveRows(snapshot.Tables["finding_checks"])
	if checkRows[1]["status"] != "running" {
		t.Fatal("restore mutated archived run state")
	}
}
