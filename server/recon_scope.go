package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"sort"
	"strconv"

	"github.com/hexsen929/openai/db"
)

func reconNetwork(raw string) string {
	ip, err := netip.ParseAddr(raw)
	if err != nil || !usableReconIP(raw) {
		return ""
	}
	bits := 48
	if ip.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(ip, bits).Masked().String()
}

// A discovered address is covered only by a declared IP/CIDR root. Automatic
// asset-link scope rows are observations and must not approve their own source.
func reconIPCovered(raw string, scope []db.TaskScope) bool {
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return false
	}
	for _, row := range scope {
		if row.Source == "auto" || row.Net == "" {
			continue
		}
		network, err := netip.ParsePrefix(row.Net)
		if err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Server) reconRegisterPendingScope(ctx context.Context, taskID, sessionID int64, ips map[string]bool) error {
	if s.m == nil || s.m.pg == nil || taskID <= 0 {
		return fmt.Errorf("task database unavailable")
	}
	scope, err := s.m.Assets().ListTaskScope(taskID)
	if err != nil {
		return err
	}
	groups := map[string][]string{}
	for ip := range ips {
		if !usableReconIP(ip) || reconIPCovered(ip, scope) {
			continue
		}
		network := reconNetwork(ip)
		if network != "" {
			groups[network] = append(groups[network], ip)
		}
	}
	networks := make([]string, 0, len(groups))
	for network := range groups {
		networks = append(networks, network)
	}
	sort.Strings(networks)
	for _, network := range networks {
		created, err := s.m.pg.UpsertReconScopeSuggestion(ctx, taskID, sessionID, network, groups[network])
		if err != nil {
			return err
		}
		if created && s.engine != nil {
			if task, ok := s.m.Task(strconv.FormatInt(taskID, 10)); ok {
				s.engine.emitActivity(task, db.Activity{Worker: "system", Kind: "text", Summary: "Passive recon found coverage network " + network + "; operator review required. Target pins are unchanged."})
			}
		}
	}
	return nil
}

func (s *Server) registerReconRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sessions/{id}/recon", s.footholdReconSession)
	mux.HandleFunc("GET /api/tasks/{id}/pending-scope", s.pendingReconScopeList)
	mux.HandleFunc("POST /api/tasks/{id}/pending-scope/{suggestionID}/decide", s.pendingReconScopeDecide)
}

func (s *Server) reconTaskID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	taskID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || taskID <= 0 {
		writeErr(w, 400, "invalid task id")
		return 0, false
	}
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "task database unavailable")
		return 0, false
	}
	// Existing task detail URLs can omit task_id. The path then supplies the
	// scope, while any explicit task/company query still has to agree with it.
	scopedRequest := r.Clone(r.Context())
	scopedURL := *r.URL
	scopedRequest.URL = &scopedURL
	query := scopedURL.Query()
	if _, present := query["task_id"]; !present {
		query.Set("task_id", strconv.FormatInt(taskID, 10))
	}
	scopedURL.RawQuery = query.Encode()
	scopedTaskID, scopeErr := s.intranetWorkspaceScope(scopedRequest, true)
	if scopeErr != nil {
		writeIntranetScopeError(w, scopeErr)
		return 0, false
	}
	if scopedTaskID != taskID {
		writeErr(w, 400, "task scope does not match task path")
		return 0, false
	}
	var live bool
	if err := s.m.pg.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND deleted_at IS NULL AND archived_at IS NULL)`, taskID).Scan(&live); err != nil {
		writeErr(w, 500, "cannot read task")
		return 0, false
	}
	if !live {
		writeErr(w, 404, "task unavailable")
		return 0, false
	}
	return taskID, true
}

func (s *Server) pendingReconScopeList(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.reconTaskID(w, r)
	if !ok {
		return
	}
	rows, err := s.m.pg.ReconScopeSuggestions(r.Context(), taskID, r.URL.Query().Get("all") == "1")
	if err != nil {
		writeErr(w, 500, "cannot read scope suggestions")
		return
	}
	writeJSON(w, 200, map[string]any{"items": rows, "target_pins_unchanged": true})
}

func (s *Server) pendingReconScopeDecide(w http.ResponseWriter, r *http.Request) {
	taskID, ok := s.reconTaskID(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("suggestionID"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "invalid suggestion id")
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := decode(w, r, &req); err != nil || (req.Action != "approve" && req.Action != "dismiss") {
		writeErr(w, 400, "action must be approve or dismiss")
		return
	}
	done, err := s.beginIntranetTaskOperation(taskID)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	defer done()
	row, err := s.m.pg.DecideReconScopeSuggestion(r.Context(), taskID, id, req.Action == "approve", "operator", r.RemoteAddr)
	if db.IsReconScopeMissing(err) {
		writeErr(w, 404, "scope suggestion unavailable")
		return
	}
	if errors.Is(err, db.ErrReconScopeConflict) {
		writeErr(w, 409, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, "cannot decide scope suggestion")
		return
	}
	writeJSON(w, 200, map[string]any{"item": row, "target_pins_unchanged": true})
}
