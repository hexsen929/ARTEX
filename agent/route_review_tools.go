package agent

import (
	"context"
	"encoding/json"
	"errors"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
)

func (t *ToolSet) RouteReviewTools() []actool.CoreTool {
	return []actool.CoreTool{t.listRouteReviews(), t.recordRouteReview()}
}

func (t *ToolSet) listRouteReviews() actool.CoreTool {
	return readTool("list_route_reviews", "Read this task's route-exhaustion matrices and independent review state. Candidate matrices come from executor facts. Review only pending/running rows and do not treat executor claims as final.", obj(map[string]any{
		"review_id": idp("optional exact route review candidate id"),
		"status":    map[string]any{"type": "string", "enum": []string{"pending", "running", "confirmed_exhausted", "not_exhausted", "unverified"}},
	}), func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
		if t.worker != db.RouteRecheckArbiterAgentKey {
			return actool.Errorf("list_route_reviews is reserved for the independent recheck_arbiter role"), nil
		}
		if t.ts == nil || t.taskID <= 0 {
			return actool.Errorf("route review requires a task-bound session"), nil
		}
		rows, err := t.ts.ListRouteReviews(ctx)
		if err != nil {
			return actool.Errorf(err.Error()), nil
		}
		var args struct {
			ReviewID json.RawMessage `json:"review_id"`
			Status   string          `json:"status"`
		}
		if len(in) > 0 {
			if err := json.Unmarshal(in, &args); err != nil {
				return actool.Errorf(err.Error()), nil
			}
		}
		id := pid(args.ReviewID)
		filtered := make([]*db.RouteReview, 0, len(rows))
		for _, row := range rows {
			if id > 0 && row.ID != id {
				continue
			}
			if args.Status != "" && row.Status != args.Status {
				continue
			}
			filtered = append(filtered, row)
		}
		return jsonResult(map[string]any{"reviews": filtered})
	})
}

func (t *ToolSet) recordRouteReview() actool.CoreTool {
	return writeTool("record_route_review", "Save an independent route review. Only the task-bound recheck_arbiter can call this. confirmed_exhausted requires at least three unique variants, changed identities and methods, evidence for every attempt, and fewer than two 429/5xx/timeout outcomes. Use not_exhausted when a viable path remains, otherwise unverified.", obj(map[string]any{
		"review_id": idp("route review id returned by list_route_reviews"),
		"verdict":   map[string]any{"type": "string", "enum": []string{"confirmed_exhausted", "not_exhausted", "unverified"}},
		"attempts": map[string]any{"type": "array", "minItems": 1, "items": obj(map[string]any{
			"variant": str("unique variant identifier"), "identity": str("identity used"), "method": str("method used"),
			"status": map[string]any{"type": "integer", "minimum": 100, "maximum": 599}, "error": str("observed error or timeout"), "evidence": str("verbatim result from this arbiter conversation"),
		}, "variant", "identity", "method", "evidence")},
		"summary": str("independent conclusion and why"), "evidence": str("observations from the independent recheck"),
	}, "review_id", "verdict", "attempts", "summary", "evidence"), func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
		if t.worker != db.RouteRecheckArbiterAgentKey {
			return actool.Errorf("only the independent recheck_arbiter role can confirm route exhaustion"), nil
		}
		if t.ts == nil || t.taskID <= 0 {
			return actool.Errorf("route review requires a task-bound session"), nil
		}
		var args struct {
			ReviewID json.RawMessage         `json:"review_id"`
			Verdict  string                  `json:"verdict"`
			Attempts []db.RouteReviewAttempt `json:"attempts"`
			Summary  string                  `json:"summary"`
			Evidence string                  `json:"evidence"`
		}
		if err := json.Unmarshal(in, &args); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		if pid(args.ReviewID) <= 0 {
			return actool.Errorf("review_id must be positive"), nil
		}
		conversationID := intercept.ConvIDFromContext(ctx)
		if conversationID <= 0 {
			return actool.Errorf("route review must run inside a persisted arbiter conversation"), nil
		}
		row, err := t.ts.RecordRouteReview(ctx, pid(args.ReviewID), conversationID, args.Verdict, args.Attempts, args.Summary, args.Evidence)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return actool.Errorf("route review canceled before saving"), nil
			}
			return actool.Errorf(err.Error()), nil
		}
		return jsonResult(map[string]any{"review_id": row.ID, "route_key": row.RouteKey, "status": row.Status, "hypothesis_id": row.HypothesisID})
	})
}
