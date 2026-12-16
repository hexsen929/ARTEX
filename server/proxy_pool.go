package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/proxypool"
)

func (s *Server) applyProxyPoolEndpoint(raw string) error {
	before := s.m.EffectiveProxy()
	if err := s.m.SetPoolProxy(raw); err != nil {
		return err
	}
	if before == s.m.EffectiveProxy() {
		return nil
	}
	if s.browser != nil {
		s.browser.InvalidateProxy()
	}
	s.cfgMu.Lock()
	cfg, on := s.llmCfg, s.llmOn
	s.cfgMu.Unlock()
	if on {
		return s.applyLLM(cfg)
	}
	return nil
}

func (s *Server) initProxyPool() {
	if s.m.pg == nil {
		return
	}
	pool, err := proxypool.New(s.ctx, filepath.Join(s.keyDir, "proxy-pool"), s.applyProxyPoolEndpoint, s.m.pg.SaveProxyPoolConfig)
	if err != nil {
		log.Printf("[proxy-pool] private runtime unavailable")
		return
	}
	s.proxyPool = pool
	cfg, err := s.m.pg.ProxyPoolConfig(s.ctx)
	if err != nil {
		// An unreadable saved config may have been enabled: protect its route
		// until the operator explicitly saves a disabled or corrected config.
		cfg = proxypool.DefaultConfig()
		cfg.Enabled = true
		_ = pool.Restore(s.ctx, cfg)
		log.Printf("[proxy-pool] saved configuration unreadable; outbound requests are blocked")
		return
	}
	if err = pool.Restore(s.ctx, cfg); err != nil {
		log.Printf("[proxy-pool] saved pool unavailable; outbound requests are blocked")
	}
}

func (s *Server) registerProxyPoolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxy-pool", s.proxyPoolStatus)
	mux.HandleFunc("PUT /api/proxy-pool/config", s.proxyPoolConfigure)
	mux.HandleFunc("POST /api/proxy-pool/import", s.proxyPoolImport)
	mux.HandleFunc("POST /api/proxy-pool/gateway", s.proxyPoolGateway)
	mux.HandleFunc("POST /api/proxy-pool/subscriptions", s.proxyPoolSubscription)
	mux.HandleFunc("POST /api/proxy-pool/subscriptions/{id}/refresh", s.proxyPoolSubscriptionRefresh)
	mux.HandleFunc("DELETE /api/proxy-pool/subscriptions/{id}", s.proxyPoolSubscriptionDelete)
	mux.HandleFunc("POST /api/proxy-pool/check", s.proxyPoolCheck)
	mux.HandleFunc("POST /api/proxy-pool/nodes/{id}/check", s.proxyPoolNodeCheck)
	mux.HandleFunc("GET /api/proxy-pool/nodes/{id}/credentials", s.proxyPoolNodeCredentials)
	mux.HandleFunc("DELETE /api/proxy-pool/nodes", s.proxyPoolNodesDelete)
	mux.HandleFunc("DELETE /api/proxy-pool/nodes/{id}", s.proxyPoolNodeDelete)
	mux.HandleFunc("PUT /api/proxy-pool/nodes/{id}", s.proxyPoolNodeConfigure)
	mux.HandleFunc("POST /api/proxy-pool/control", s.proxyPoolControl)
}

func (s *Server) requireProxyPool(w http.ResponseWriter) bool {
	if s.proxyPool == nil {
		writeErr(w, 503, "proxy pool runtime is unavailable")
		return false
	}
	return true
}

func proxyPoolDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6<<20))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "invalid or oversized proxy-pool request")
		return false
	}
	return true
}

func proxyPoolResponse(pool *proxypool.Manager) map[string]any {
	c := pool.Config()
	subscriptions := []map[string]any{}
	for _, sub := range c.Subscriptions {
		subscriptions = append(subscriptions, map[string]any{"id": sub.ID, "name": sub.Name, "url_set": sub.URL != ""})
	}
	nodes := []proxypool.NodeView{}
	for _, n := range c.Nodes {
		nodes = append(nodes, proxypool.ViewNode(n))
	}
	return map[string]any{"status": pool.Snapshot(), "config": map[string]any{"enabled": c.Enabled, "auto": c.Auto, "mihomo_path": c.MihomoPath, "health_url": c.HealthURL, "health_interval_seconds": c.HealthIntervalSeconds, "health_timeout_ms": c.HealthTimeoutMS, "rotate_seconds": c.RotateSeconds, "exhaustion": c.Exhaustion, "pinned_id": c.PinnedID, "subscriptions": subscriptions, "nodes": nodes, "legacy_imported": c.LegacyImported, "native_supported": proxypool.UsesNative(c)}}
}

func (s *Server) proxyPoolNodeConfigure(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		Disabled *bool   `json:"disabled"`
		Name     *string `json:"name"`
		Username *string `json:"username"`
		Password *string `json:"password"`
		Cipher   *string `json:"cipher"`
		UUID     *string `json:"uuid"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	if req.Disabled == nil && req.Name == nil && req.Username == nil && req.Password == nil && req.Cipher == nil && req.UUID == nil {
		writeErr(w, 400, "node update is required")
		return
	}
	c := s.proxyPool.Config()
	found := false
	for i := range c.Nodes {
		if c.Nodes[i].ID != r.PathValue("id") {
			continue
		}
		found = true
		if req.Disabled != nil {
			c.Nodes[i].Disabled = *req.Disabled
			if *req.Disabled && c.PinnedID == c.Nodes[i].ID {
				c.PinnedID = ""
			}
		}
		if req.Name != nil {
			c.Nodes[i].Name = strings.TrimSpace(*req.Name)
		}
		if req.Username != nil {
			c.Nodes[i].Username = *req.Username
		}
		if req.Password != nil {
			c.Nodes[i].Password = *req.Password
		}
		if req.Cipher != nil {
			c.Nodes[i].Cipher = *req.Cipher
		}
		if req.UUID != nil {
			c.Nodes[i].UUID = *req.UUID
		}
	}
	if !found {
		writeErr(w, 404, "proxy node not found")
		return
	}
	if err := s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}

func (s *Server) proxyPoolNodeCredentials(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	id := r.PathValue("id")
	for _, n := range s.proxyPool.Config().Nodes {
		if n.ID == id {
			writeJSON(w, 200, map[string]string{"username": n.Username, "password": n.Password, "cipher": n.Cipher, "uuid": n.UUID})
			return
		}
	}
	writeErr(w, 404, "proxy node not found")
}

func (s *Server) proxyPoolNodeCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	if err := s.proxyPool.StartChecks([]string{r.PathValue("id")}); err != nil {
		code := 400
		if err.Error() == "proxy node not found" {
			code = 404
		} else if strings.Contains(err.Error(), "already being checked") {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, 202, proxyPoolResponse(s.proxyPool))
}

func (s *Server) proxyPoolCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		NodeIDs []string `json:"node_ids"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	if len(req.NodeIDs) > proxypool.MaxNodes {
		writeErr(w, 400, "too many proxy nodes to check")
		return
	}
	if err := s.proxyPool.StartChecks(req.NodeIDs); err != nil {
		code := 400
		if err.Error() == "proxy node not found" {
			code = 404
		} else if strings.Contains(err.Error(), "already being checked") {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, 202, proxyPoolResponse(s.proxyPool))
}

func (s *Server) proxyPoolStatus(w http.ResponseWriter, r *http.Request) {
	if s.requireProxyPool(w) {
		writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
	}
}

func (s *Server) proxyPoolConfigure(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		Enabled               *bool   `json:"enabled"`
		Auto                  *bool   `json:"auto"`
		MihomoPath            *string `json:"mihomo_path"`
		HealthURL             *string `json:"health_url"`
		HealthIntervalSeconds *int    `json:"health_interval_seconds"`
		HealthTimeoutMS       *int    `json:"health_timeout_ms"`
		RotateSeconds         *int    `json:"rotate_seconds"`
		Exhaustion            *string `json:"exhaustion"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	c := s.proxyPool.Config()
	if req.Enabled != nil {
		c.Enabled = *req.Enabled
	}
	if req.Auto != nil {
		c.Auto = *req.Auto
	}
	if req.MihomoPath != nil {
		c.MihomoPath = strings.TrimSpace(*req.MihomoPath)
	}
	if req.HealthURL != nil {
		c.HealthURL = strings.TrimSpace(*req.HealthURL)
	}
	if req.HealthIntervalSeconds != nil {
		c.HealthIntervalSeconds = *req.HealthIntervalSeconds
	}
	if req.HealthTimeoutMS != nil {
		c.HealthTimeoutMS = *req.HealthTimeoutMS
	}
	if req.RotateSeconds != nil {
		c.RotateSeconds = *req.RotateSeconds
	}
	if req.Exhaustion != nil {
		c.Exhaustion = *req.Exhaustion
	}
	if err := s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}

func (s *Server) proxyPoolImport(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	report, err := proxypool.ParseSubscription([]byte(req.Content))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	c := s.proxyPool.Config()
	before := len(c.Nodes)
	c.Nodes = proxypool.MergeNodes(c.Nodes, report.Nodes)
	if err = s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	out := proxyPoolResponse(s.proxyPool)
	out["accepted"] = report.Accepted
	out["rejected"] = report.Rejected
	out["added"] = len(c.Nodes) - before
	writeJSON(w, 200, out)
}

func (s *Server) proxyPoolGateway(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		URI           string `json:"uri"`
		Name          string `json:"name"`
		Country       string `json:"country"`
		StickyMinutes int    `json:"sticky_minutes"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	n, err := proxypool.ParseURI(req.URI)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if n.Type != "http" && n.Type != "socks5" {
		writeErr(w, 400, "commercial gateway must use HTTP(S) or SOCKS5")
		return
	}
	n.ID = ""
	n.Country = req.Country
	n.StickyMinutes = req.StickyMinutes
	if req.Name != "" {
		n.Name = req.Name
	}
	c := s.proxyPool.Config()
	c.Nodes = append(c.Nodes, n)
	if err = s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}

func fetchProxySubscription(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(raw) > 8192 {
		return nil, errors.New("subscription requires an HTTPS URL without userinfo or fragment")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errors.New("subscription redirect rejected")
		}
		return nil
	}}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, errors.New("invalid subscription URL")
	}
	req.Header.Set("User-Agent", "OpenAI-ProxyPool/1.0")
	req.Header.Set("Accept", "application/yaml, application/json, text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("subscription fetch failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("subscription server did not return success")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, proxypool.MaxSubscriptionBytes+1))
	if err != nil || len(data) > proxypool.MaxSubscriptionBytes {
		return nil, errors.New("subscription is oversized or unreadable")
	}
	return data, nil
}

func (s *Server) proxyPoolSubscription(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	data, err := fetchProxySubscription(r.Context(), req.URL)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	report, err := proxypool.ParseSubscription(data)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	c := s.proxyPool.Config()
	c.Subscriptions = append(c.Subscriptions, proxypool.Subscription{Name: req.Name, URL: req.URL})
	c.Nodes = proxypool.MergeNodes(c.Nodes, report.Nodes)
	if err = s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}
func (s *Server) proxyPoolSubscriptionRefresh(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	c := s.proxyPool.Config()
	var raw string
	for _, sub := range c.Subscriptions {
		if sub.ID == r.PathValue("id") {
			raw = sub.URL
			break
		}
	}
	if raw == "" {
		writeErr(w, 404, "subscription not found")
		return
	}
	data, err := fetchProxySubscription(r.Context(), raw)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	report, err := proxypool.ParseSubscription(data)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	c.Nodes = proxypool.MergeNodes(c.Nodes, report.Nodes)
	if err = s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}
func (s *Server) proxyPoolSubscriptionDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	c := s.proxyPool.Config()
	found := false
	next := []proxypool.Subscription{}
	for _, sub := range c.Subscriptions {
		if sub.ID == r.PathValue("id") {
			found = true
		} else {
			next = append(next, sub)
		}
	}
	if !found {
		writeErr(w, 404, "subscription not found")
		return
	}
	c.Subscriptions = next
	if err := s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}
func (s *Server) proxyPoolNodeDelete(w http.ResponseWriter, r *http.Request) {
	s.proxyPoolDeleteNodes(w, r, []string{r.PathValue("id")})
}

func (s *Server) proxyPoolNodesDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > proxypool.MaxNodes {
		writeErr(w, 400, "select between 1 and 1000 proxy nodes")
		return
	}
	s.proxyPoolDeleteNodes(w, r, req.IDs)
}

func (s *Server) proxyPoolDeleteNodes(w http.ResponseWriter, r *http.Request, ids []string) {
	if !s.requireProxyPool(w) {
		return
	}
	c := s.proxyPool.Config()
	toDelete := make(map[string]bool, len(ids))
	for _, id := range ids {
		toDelete[id] = true
	}
	found := make(map[string]bool, len(toDelete))
	next := make([]proxypool.Node, 0, len(c.Nodes))
	for _, n := range c.Nodes {
		if toDelete[n.ID] {
			found[n.ID] = true
		} else {
			next = append(next, n)
		}
	}
	if len(found) != len(toDelete) {
		writeErr(w, 404, "one or more proxy nodes were not found")
		return
	}
	c.Nodes = next
	if toDelete[c.PinnedID] {
		c.PinnedID = ""
	}
	hasActiveNode := false
	for _, node := range c.Nodes {
		if !node.Disabled {
			hasActiveNode = true
			break
		}
	}
	if c.Enabled && !hasActiveNode {
		c.Enabled = false
		c.PinnedID = ""
	}
	if err := s.proxyPool.Configure(r.Context(), c); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}
func (s *Server) proxyPoolControl(w http.ResponseWriter, r *http.Request) {
	if !s.requireProxyPool(w) {
		return
	}
	var req struct {
		Action string `json:"action"`
		NodeID string `json:"node_id"`
	}
	if !proxyPoolDecode(w, r, &req) {
		return
	}
	if err := s.proxyPool.Control(r.Context(), req.Action, req.NodeID); err != nil {
		code := 400
		if errors.Is(err, proxypool.ErrExhausted) {
			code = 409
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, 200, proxyPoolResponse(s.proxyPool))
}

func (s *Server) proxyPoolTools() []actool.CoreTool {
	readOnly := func(in json.RawMessage) bool {
		var req struct {
			Action string `json:"action"`
		}
		return json.Unmarshal(in, &req) == nil && req.Action == "status"
	}
	return []actool.CoreTool{actool.Build(actool.Spec{
		Name: "proxy_pool_control", Description: "Inspect the managed outbound proxy pool or explicitly control auto switching, rotation and pinning. Does not change credentials, subscriptions, approval rules, target scope or application settings. Pool configuration must already be enabled by the operator.",
		Schema:   objSchema(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"status", "auto_on", "auto_off", "rotate", "pin", "unpin", "check"}}, "node_id": strParam("Existing pool node id, required for pin")}, "action"),
		ReadOnly: readOnly, Concurrent: readOnly,
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			if s.proxyPool == nil {
				return actool.Errorf("proxy pool runtime is unavailable"), nil
			}
			var req struct {
				Action string `json:"action"`
				NodeID string `json:"node_id"`
			}
			if json.Unmarshal(in, &req) != nil {
				return actool.Errorf("invalid proxy pool input"), nil
			}
			if req.Action != "status" {
				if err := s.proxyPool.Control(ctx, req.Action, req.NodeID); err != nil {
					return actool.Errorf(err.Error()), nil
				}
			}
			out, _ := json.Marshal(s.proxyPool.Snapshot())
			return actool.Text(string(out)), nil
		},
	})}
}

func (s *Server) seedProxyPoolTools() {
	if s.m.pg == nil {
		return
	}
	for _, tool := range s.proxyPoolTools() {
		schema, err := json.Marshal(tool.InputSchema())
		if err != nil {
			continue
		}
		if err = s.m.pg.SeedTool(tool.Name(), tool.Description(), schema, json.RawMessage(`[]`)); err != nil {
			log.Printf("[proxy-pool] tool registration unavailable")
		}
	}
}
