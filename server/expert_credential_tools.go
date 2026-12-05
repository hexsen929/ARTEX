package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
)

// The task comes from the server-created run, never from a model-supplied ID.
// Task-bound conversations must still own their persisted task/role association
// at each call. The operation fence participates in archive/delete draining.
func (s *Server) beginExpertToolTask(ctx context.Context) (int64, func(), error) {
	ri := agent.RunInfoFrom(ctx)
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	if ri.TaskID <= 0 || s == nil || s.m == nil || s.m.pg == nil {
		return 0, nil, errors.New("this tool requires a server-bound active task")
	}
	task, ok := s.m.Task(strconv.FormatInt(ri.TaskID, 10))
	if !ok || task.Store == nil || ri.ExplorationID != 0 && ri.ExplorationID != task.ExpID {
		return 0, nil, errors.New("the run's source task is unavailable or changed")
	}
	done, err := s.beginIntranetTaskOperation(ri.TaskID)
	if err != nil {
		return 0, nil, err
	}
	if convID := intercept.ConvIDFromContext(ctx); convID > 0 {
		err = s.validateTaskExpertTargetScope(ctx, ri.TaskID, convID)
	} else {
		var available bool
		err = s.m.pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks t
 WHERE t.id=$1 AND t.deleted_at IS NULL AND t.archived_at IS NULL AND NOT t.paused
 AND t.status NOT IN ('done','failed','timeout')
 AND NOT EXISTS(SELECT 1 FROM task_archives x WHERE x.task_id=t.id AND x.state!='archive_failed'))`, ri.TaskID).Scan(&available)
		if err == nil && !available {
			err = errors.New("the source task is paused, terminal, archived or removed")
		}
	}
	if err != nil {
		done()
		return 0, nil, err
	}
	return ri.TaskID, done, nil
}

// Strict decoding keeps task selection and verified status out of model input,
// including when Call is used without the harness's JSON-schema validation.
func decodeExpertToolInput(raw json.RawMessage, out any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if len(raw) > 1<<20 || raw[0] != '{' {
		return errors.New("expected one bounded JSON object containing declared fields only")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return errors.New("invalid JSON object or undeclared tool input field")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("expected exactly one JSON object")
	}
	return nil
}

func expertCredentialError(err error) (actool.Result, error) {
	if errors.Is(err, db.ErrCapturedCredentialInvalid) {
		return actool.Errorf(err.Error()), nil
	}
	return actool.Errorf("credential inventory operation failed; no secret was returned"), nil
}

func (s *Server) expertCredentialTools() []actool.CoreTool {
	addSchema := objSchema(map[string]any{
		"kind":                 map[string]any{"type": "string", "enum": []string{"password", "hash", "token", "api_key", "certificate", "ssh_key", "other"}},
		"domain":               strParam("Explicit host or realm label; no URL or access values"),
		"username":             strParam("Original username, encrypted in the task inventory"),
		"secret":               strParam("Original credential value, encrypted in the task inventory; never returned"),
		"note":                 strParam("Credential provenance and observation, encrypted in the task inventory"),
		"source_host_asset_id": map[string]any{"type": "integer", "minimum": 1, "description": "Optional asset belonging to this task"},
		"source_intent_id":     map[string]any{"type": "integer", "minimum": 1, "description": "Optional intent belonging to this task"},
		"source_session_id":    map[string]any{"type": "integer", "minimum": 1, "description": "Optional owned or explicitly shared session"},
	}, "kind", "secret")
	addSchema["additionalProperties"] = false
	add := wrTool("add_credential", "Record a discovered credential in the current server-bound task's encrypted inventory. Provide its original value and provenance. Returns masked metadata only, with verified=false; this does not create a test account, authenticate, reveal stored secrets or mark success.", addSchema,
		func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var input struct {
				Kind              string `json:"kind"`
				Domain            string `json:"domain"`
				Username          string `json:"username"`
				Secret            string `json:"secret"`
				Note              string `json:"note"`
				SourceHostAssetID int64  `json:"source_host_asset_id"`
				SourceIntentID    int64  `json:"source_intent_id"`
				SourceSessionID   int64  `json:"source_session_id"`
			}
			if err := decodeExpertToolInput(raw, &input); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			taskID, done, err := s.beginExpertToolTask(ctx)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			defer done()
			item, err := s.m.pg.CreateCapturedCredential(ctx, taskID, db.CapturedCredentialInput{
				Kind: input.Kind, Domain: input.Domain, Username: input.Username, Secret: input.Secret, Note: input.Note,
				Source: "import", SourceTaskID: taskID, SourceHostAssetID: input.SourceHostAssetID,
				SourceIntentID: input.SourceIntentID, SourceSessionID: input.SourceSessionID,
			})
			if err != nil {
				return expertCredentialError(err)
			}
			return jsonResult(item)
		})
	listSchema := objSchema(map[string]any{
		"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
		"offset": map[string]any{"type": "integer", "minimum": 0, "maximum": 1000000},
	})
	listSchema["additionalProperties"] = false
	list := roTool("list_credentials", "List masked credential inventory metadata for the current server-bound task only. No usernames, secret values or encrypted payloads are returned. Does not include or modify test accounts.", listSchema,
		func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var input struct {
				Limit  *int `json:"limit"`
				Offset int  `json:"offset"`
			}
			if err := decodeExpertToolInput(raw, &input); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			limit := 50
			if input.Limit != nil {
				limit = *input.Limit
			}
			if limit < 1 || limit > 100 || input.Offset < 0 || input.Offset > 1000000 {
				return actool.Errorf("invalid inventory pagination"), nil
			}
			taskID, done, err := s.beginExpertToolTask(ctx)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			defer done()
			page, err := s.m.pg.ListCapturedCredentials(ctx, taskID, limit, input.Offset)
			if err != nil {
				return expertCredentialError(err)
			}
			return jsonResult(page)
		})
	planSchema := objSchema(map[string]any{
		"domain":   strParam("Explicit candidate host or realm label"),
		"asset_id": map[string]any{"type": "integer", "minimum": 1, "description": "Explicit candidate asset in this task"},
	})
	planSchema["additionalProperties"] = false
	plan := roTool("credential_reuse_plan", "Suggest credential inventory IDs matching an explicit domain or task asset, using metadata only. Requires the current server-bound task. No stored secret is exposed, no connection or login is attempted, and actions_taken is always zero.", planSchema,
		func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
			var target db.CredentialSuggestionTarget
			if err := decodeExpertToolInput(raw, &target); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			taskID, done, err := s.beginExpertToolTask(ctx)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			defer done()
			if target.AssetID > 0 {
				var own bool
				if err := s.m.pg.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM task_asset_links WHERE task_id=$1 AND asset_id=$2)`, taskID, target.AssetID).Scan(&own); err != nil || !own {
					return actool.Errorf("candidate asset does not belong to the source task"), nil
				}
			}
			page, err := s.m.pg.CapturedCredentialPlanCandidates(ctx, taskID, target)
			if err != nil {
				return expertCredentialError(err)
			}
			items, err := db.CredentialReuseSuggestions(taskID, target, page.Items)
			if err != nil {
				return expertCredentialError(err)
			}
			return jsonResult(map[string]any{"items": items, "total_candidates": page.Total, "truncated": page.Total > len(page.Items), "actions_taken": 0})
		})
	return []actool.CoreTool{add, list, plan}
}
