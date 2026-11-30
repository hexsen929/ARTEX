package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
)

func TestRemoteConversationResourcePinningAndRevocation(t *testing.T) {
	s, token, _ := pocTestServer(t)
	w := reportPortRequest(t, s, token, "POST", "/api/vps", map[string]any{"kind": "ssh", "host": "remote.fixture.invalid", "port": 22, "user": "fixture", "enabled": true})
	var host vpsHost
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &host) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	defer s.m.pg.Exec(`DELETE FROM vps_hosts WHERE id=$1`, host.ID)
	path := fmt.Sprintf("/api/remote-conversations/vps/%d", host.ID)
	if w = reportPortRequest(t, s, "", "POST", path, map[string]any{}); w.Code != 401 {
		t.Fatal("anonymous remote binding", w.Code)
	}
	w = reportPortRequest(t, s, token, "POST", path, map[string]any{"agent_key": "pentest"})
	var created struct {
		ID int64 `json:"conversation_id"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil || created.ID == 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	defer s.m.pg.Exec(`DELETE FROM conversations WHERE id=$1`, created.ID)
	row, err := s.remoteConversation(t.Context(), created.ID)
	if err != nil || row == nil || row.Revision != host.Version {
		t.Fatal(row, err)
	}
	if err = s.validateRemoteConversation(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	old, err := s.m.pg.GetTool("vps_exec")
	if err != nil || old == nil {
		t.Fatal(old, err)
	}
	defer s.m.pg.Exec(`UPDATE tools SET enabled=$2 WHERE key=$1`, old.Key, old.Enabled)
	if _, err = s.m.pg.Exec(`UPDATE tools SET enabled=false WHERE key='vps_exec'`); err != nil {
		t.Fatal(err)
	}
	tools := s.remoteConversationTools(row)
	result, err := tools[0].Call(t.Context(), json.RawMessage(`{"command":"synthetic-not-executed"}`), nil)
	if err != nil || !result.IsError {
		t.Fatal("revoked native binding accepted", result, err)
	}
	if _, err = s.m.pg.Exec(`UPDATE vps_hosts SET version=version+1 WHERE id=$1`, host.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.validateRemoteConversation(t.Context(), row); err == nil {
		t.Fatal("edited destination did not revoke pinned conversation")
	}
}

func TestRemoteTaskDeletionCannotDowngradeToGlobalChat(t *testing.T) {
	s, token, _ := pocTestServer(t)
	task, err := s.m.CreateTask("remote binding fixture", "synthetic", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() { _, _ = s.m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	var host int64
	if err = s.m.pg.QueryRow(`INSERT INTO vps_hosts(host,enabled)VALUES('fixture.invalid',true)RETURNING id`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.Exec(`DELETE FROM vps_hosts WHERE id=$1`, host)
	row := &remoteConversation{AgentKey: "pentest", Kind: "vps", ResourceID: host, Revision: 1, TaskID: sql.NullInt64{Int64: tid, Valid: true}}
	var conv int64
	if err = s.m.pg.QueryRow(`INSERT INTO conversations(agent_key,title)VALUES('pentest','fixture')RETURNING id`).Scan(&conv); err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.Exec(`DELETE FROM conversations WHERE id=$1`, conv)
	row.ConversationID = conv
	if _, err = s.m.pg.Exec(`INSERT INTO remote_conversations(conversation_id,task_id,agent_key,kind,resource_id,resource_revision)VALUES($1,$2,'pentest','vps',$3,1)`, conv, tid, host); err != nil {
		t.Fatal(err)
	}
	if _, err = s.m.pg.Exec(`UPDATE tasks SET deleted_at=now() WHERE id=$1`, tid); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.remoteConversation(context.Background(), conv)
	if err != nil || loaded == nil || !loaded.TaskID.Valid {
		t.Fatal("remote task identity lost", loaded, err)
	}
	if err = s.validateRemoteConversation(t.Context(), loaded); err == nil {
		t.Fatal("deleted source task still usable")
	}
	if w := reportPortRequest(t, s, token, "POST", fmt.Sprintf("/api/remote-conversations/vps/%d", host), map[string]any{"task_id": tid}); w.Code != 409 {
		t.Fatal("binding deleted source", w.Code, w.Body.String())
	}
}
