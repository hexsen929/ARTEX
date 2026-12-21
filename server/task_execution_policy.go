package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/egress"
	"github.com/hexsen929/openai/intercept"
)

func effectiveActionLevel(level int) int {
	if level > 0 && level <= 3 {
		return level
	}
	switch egress.CurrentProfile().Name {
	case "quiet":
		return 1
	case "balanced":
		return 2
	case "aggressive":
		return 3
	default:
		return 1
	}
}

func (m *Manager) taskActionPolicy(t *Task) func(context.Context, string, []byte, string, string) error {
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	return func(ctx context.Context, tool string, input []byte, rawURL, method string) error {
		a := intercept.AssessAction(tool, input, rawURL, method)
		if !a.Network {
			return nil
		}
		policy, err := m.pg.TaskExecutionPolicy(ctx, taskID)
		if err != nil {
			return errors.New("task exposure policy unavailable; action was not executed")
		}
		allowed := effectiveActionLevel(t.NoiseLevel())
		reason := []string{}
		risks, err := m.pg.ListTaskTargetRisks(ctx, taskID)
		if err != nil {
			return errors.New("task target risk unavailable; action was not executed")
		}
		for _, target := range a.Targets {
			for _, risk := range risks {
				if strings.EqualFold(target.Host, risk.Host) {
					if risk.DiscoveryRisk >= 80 || risk.BusinessImpact >= 5 {
						a.RequiredLevel = max(a.RequiredLevel, 3)
					} else if risk.DiscoveryRisk >= 60 || risk.ResponseLevel >= 5 {
						a.RequiredLevel = max(a.RequiredLevel, 2)
					}
				}
			}
		}
		if a.RequiredLevel > allowed {
			reason = append(reason, fmt.Sprintf("action needs L%d, current task permits L%d (%s)", a.RequiredLevel, allowed, a.Reason))
		}
		route := m.TaskProxyRouteStatus(ctx, taskID)
		if route.Mode == "blocked" {
			return errors.New("task egress is unavailable; direct fallback is blocked")
		}
		if policy.EffectiveExposureMode == "require_proxy" && route.Mode == "direct" {
			return errors.New("this task requires a working proxy; no proxy is selected and direct execution is blocked")
		}
		if policy.EffectiveExposureMode == "prefer_proxy" && route.Mode == "direct" {
			reason = append(reason, "no proxy is selected; this action would use a direct connection")
		}
		if len(reason) == 0 {
			return nil
		}
		raw, _ := json.Marshal(struct {
			Tool, URL, Method, Mode, Route string
			Level, Required                int
			Input                          json.RawMessage
		}{tool, rawURL, a.Method, policy.EffectiveExposureMode, route.Mode, allowed, a.RequiredLevel, input})
		scope, _ := intercept.TargetScopeFromContext(ctx)
		if scope.Interceptor == nil {
			return errors.New("task policy requires approval but the approval service is unavailable")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		decision := intercept.Decision{RuleName: "Task risk and exposure policy", Action: "ask", Message: strings.Join(reason, ". "), TimeoutEnabled: true, TimeoutSeconds: 300, TimeoutAction: "deny"}
		callInput := input
		if len(callInput) == 0 {
			callInput = raw
		}
		if !scope.Interceptor.HandleAsk(ctx, intercept.ConvIDFromContext(ctx), decision, tool, callInput) {
			return errors.New("task risk or direct-egress approval was not granted; action was not executed")
		}
		return nil
	}
}

func (s *Server) taskExecutionPolicyGet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	task, err := s.m.pg.GetTask(id)
	if err != nil {
		writeErr(w, 500, "could not read task")
		return
	}
	if task == nil {
		writeErr(w, 404, "task not found")
		return
	}
	p, err := s.m.pg.TaskExecutionPolicy(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "could not read task policy")
		return
	}
	writeJSON(w, 200, map[string]any{"policy": p, "effective_noise_level": effectiveActionLevel(task.ExtNoiseLevel), "route": s.m.TaskProxyRouteStatus(r.Context(), id)})
}
func (s *Server) taskExecutionPolicySet(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid task id")
		return
	}
	var request struct {
		ExposureMode string `json:"exposure_mode"`
	}
	if err := decode(w, r, &request); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if task, err := s.m.pg.GetTask(id); err != nil || task == nil {
		writeErr(w, 404, "task not found")
		return
	}
	p, err := s.m.pg.SetTaskExposureMode(r.Context(), id, request.ExposureMode)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"policy": p})
}

var _ = db.ValidExposureMode
