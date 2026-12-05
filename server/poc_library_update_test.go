package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/kb"
)

func TestPOCLibraryExplicitUpdateRequiresCurrentVersionAndKnownFields(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	entry := kb.Entry{Code: prefix, Title: "human title", Category: "protocol", Content: "human body", EngagementName: "private-fixture"}
	if code, out := pocRequest(t, s, token, http.MethodPost, "/api/kb/entry", entry); code != 200 {
		t.Fatal(code, out)
	}
	_, current := pocRequest(t, s, token, http.MethodGet, "/api/kb/entry?code="+prefix, nil)
	request := map[string]any{"code": prefix, "expected_updated_at": current["updated_at"], "patch": map[string]string{"usage": "new usage"}}
	if code, out := pocRequest(t, s, token, http.MethodPatch, "/api/kb/entry", request); code != 200 || out["updated"] != true {
		t.Fatal(code, out)
	}
	if code, out := pocRequest(t, s, token, http.MethodPatch, "/api/kb/entry", request); code != 409 {
		t.Fatal("stale update was not rejected", code, out)
	}
	request["patch"] = map[string]int{"hit_count": 0}
	if code, out := pocRequest(t, s, token, http.MethodPatch, "/api/kb/entry", request); code != 400 {
		t.Fatal("system field patch accepted", code, out)
	}
	get := workflowTool(t, s.pocLibraryTools(), "kb_get")
	read, _ := json.Marshal(map[string]string{"code": prefix})
	result, err := get.Call(context.Background(), read, nil)
	var readEntry kb.Entry
	if err != nil || result.IsError || json.Unmarshal([]byte(result.Flatten()), &readEntry) != nil {
		t.Fatal(result.Flatten(), err)
	}
	update := workflowTool(t, s.pocLibraryTools(), "kb_update")
	raw, _ := json.Marshal(map[string]any{"code": prefix, "expected_updated_at": readEntry.UpdatedAt, "patch": map[string]string{"description": "explicit description"}})
	result, err = update.Call(context.Background(), raw, nil)
	if err != nil || result.IsError || !strings.Contains(result.Flatten(), `"updated":true`) {
		t.Fatal(result.Flatten(), err)
	}
	_, got := pocRequest(t, s, token, http.MethodGet, "/api/kb/entry?code="+prefix, nil)
	if got["content"] != entry.Content || got["title"] != entry.Title || got["usage"] != "new usage" || got["description"] != "explicit description" || got["hit_count"] != float64(1) {
		t.Fatal(got)
	}
}

func TestPOCLibrarySmallArrayImportAndPublicExportProjection(t *testing.T) {
	s, token, prefix := pocTestServer(t)
	entry := kb.Entry{Code: prefix, Title: "reference", Category: "protocol", Content: "public fixture", EngagementID: "private-task", EngagementName: "private-project", AssetTarget: "private-target", UsedOn: "private-use", FoundByAgent: "private-agent", CreatedBy: "private-author"}
	if code, out := pocRequest(t, s, token, http.MethodPost, "/api/kb/import", []kb.Entry{entry}); code != 200 || out["imported"] != float64(1) {
		t.Fatal("small bare-array import failed", code, out)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/kb/export?mode=backup&include_private=1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var out struct {
		Entries []map[string]any `json:"entries"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatal(rec.Code, rec.Body.String())
	}
	found := false
	for _, item := range out.Entries {
		if item["code"] != prefix {
			continue
		}
		found = true
		for _, field := range []string{"engagement_id", "engagement_name", "asset_target", "used_on", "hit_count", "found_by_agent", "created_by", "source_finding_id", "origin_finding_id", "path", "id"} {
			if _, present := item[field]; present {
				t.Fatalf("public export exposed field %q", field)
			}
		}
	}
	if !found {
		t.Fatal("export omitted imported fixture")
	}
}

func TestPOCPreflightUsesTheCurrentIntentInsteadOfOnlyTaskDescription(t *testing.T) {
	s, _, prefix := pocTestServer(t)
	ctx := context.Background()
	task, err := s.m.CreateTask("generic fixture", "generic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = s.m.pg.DeleteTask(id) })
	storedTask, err := s.m.pg.GetTask(id)
	if err != nil || storedTask == nil {
		t.Fatal(storedTask, err)
	}
	intent, err := s.m.pg.Exploration(storedTask.ExplorationID).AddIntent(map[string]any{"summary": prefix + " late-product"}, 5, nil, "planner")
	if err != nil {
		t.Fatal(err)
	}
	entry := kb.Entry{Code: prefix, Title: prefix + " late-product", Category: "protocol", Content: "synthetic reference"}
	if _, _, err = s.m.pg.KBPut(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if err = s.m.pg.SaveKBConfig(ctx, kb.Config{Preflight: true}); err != nil {
		t.Fatal(err)
	}
	refs := s.pocReferences(agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id, ExplorationID: storedTask.ExplorationID, IntentID: intent}), "worker")
	if !strings.Contains(refs, prefix) {
		t.Fatal("current intent reference was not retrieved", refs)
	}
}

func TestPOCLibraryUpdateToolKeepsSourceFindingTaskBoundary(t *testing.T) {
	s, _, prefix := pocTestServer(t)
	ctx := context.Background()
	task, err := s.m.CreateTask("source update fixture", "fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() {
		_, _ = s.m.pg.Exec(`DELETE FROM kb_entries WHERE code=$1`, prefix)
		_, _ = s.m.pg.DeleteFindingsByTask(id)
		_ = s.m.pg.DeleteTask(id)
	})
	finding, err := s.m.pg.AddFinding(id, 0, "protocol", "synthetic source", "low", "fixture summary", "fixture evidence", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	entry := kb.Entry{Code: prefix, Title: "linked fixture", Category: "protocol", Content: "synthetic body", SourceFindingID: finding}
	if _, _, err := s.m.pg.KBPut(ctx, entry); err != nil {
		t.Fatal(err)
	}
	current, err := s.m.pg.KBGet(ctx, prefix, false, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"code": prefix, "expected_updated_at": current.UpdatedAt, "patch": map[string]string{"usage": "explicit usage"}})
	tool := workflowTool(t, s.pocLibraryTools(), "kb_update")
	foreign, err := tool.Call(agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id + 100000}), raw, nil)
	if err != nil || !foreign.IsError {
		t.Fatal("cross-task source editorial update accepted", foreign.Flatten(), err)
	}
	allowed, err := tool.Call(agent.WithRunInfo(ctx, agent.RunInfo{TaskID: id}), raw, nil)
	if err != nil || allowed.IsError {
		t.Fatal(allowed.Flatten(), err)
	}
}
