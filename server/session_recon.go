package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
	"github.com/hexsen929/openai/recon"
	"github.com/hexsen929/openai/session"
)

type passiveReconCommand struct{ key, command string }

// These commands read the already-connected host's local tables. No discovery
// packets, credential collection or automatic scope expansion are performed.
func passiveReconCommands(os string) []passiveReconCommand {
	if strings.EqualFold(os, "windows") {
		return []passiveReconCommand{{"nics", "ipconfig /all"}, {"routes", "route print -4"}, {"neighbors", "arp -a"}, {"hosts", `type %SystemRoot%\System32\drivers\etc\hosts`}, {"conns", "netstat -ano"}}
	}
	if os == "darwin" {
		return []passiveReconCommand{{"nics", "ifconfig -a"}, {"routes", "netstat -rn"}, {"neighbors", "arp -an"}, {"hosts", "cat /etc/hosts"}, {"conns", "netstat -an"}}
	}
	return []passiveReconCommand{
		{"nics", "ip -o -4 addr show 2>/dev/null || ifconfig -a 2>/dev/null"},
		{"routes", "ip route 2>/dev/null || route -n 2>/dev/null"},
		{"neighbors", "ip neigh 2>/dev/null || arp -a 2>/dev/null"},
		{"hosts", "cat /etc/hosts 2>/dev/null"},
		{"conns", "ss -antu 2>/dev/null || netstat -an 2>/dev/null"},
	}
}

func usableReconIP(raw string) bool {
	ip, err := netip.ParseAddr(raw)
	return err == nil && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLinkLocalUnicast() && raw != "255.255.255.255"
}

func reconTargetOS(rec *db.SessionRecord) string {
	if rec == nil {
		return "linux"
	}
	var secret session.Secret
	if json.Unmarshal(rec.Secret, &secret) == nil {
		candidate := secret.Platform
		if secret.TargetOS != "" {
			candidate = secret.TargetOS
		}
		if secret.Options != nil && secret.Options.TargetOS != "" {
			candidate = secret.Options.TargetOS
		}
		switch strings.ToLower(candidate) {
		case "windows", "win", "win32":
			return "windows"
		case "darwin", "macos":
			return "darwin"
		case "linux", "unix":
			return "linux"
		}
	}
	if rec.Lang == "aspx" || rec.Lang == "aspxenc" {
		return "windows"
	}
	return "linux"
}

func (s *Server) sessionReconTool() actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "session_recon",
		Description: "Read local interface, route, neighbor, hosts and connection tables through an existing task-owned session. Record observed assets and facts, and propose new coverage networks for an operator. Discovery never approves network access; the task target gate remains in force.",
		Schema:      objSchema(map[string]any{"session_id": map[string]any{"type": "integer"}, "os": map[string]any{"type": "string", "enum": []string{"linux", "darwin", "windows"}}}, "session_id"),
		ReadOnly:    func(json.RawMessage) bool { return false },
		Permissions: sessionPerm,
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var req struct {
				SessionID int64  `json:"session_id"`
				OS        string `json:"os"`
			}
			if err := json.Unmarshal(in, &req); err != nil {
				return actool.Errorf("invalid recon request"), nil
			}
			out, err := s.runSessionRecon(ctx, req.SessionID, req.OS)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(out)
		},
	})
}

func (s *Server) runSessionRecon(ctx context.Context, sessionID int64, os string) (map[string]any, error) {
	ri := agent.RunInfoFrom(ctx)
	if ri.TaskID <= 0 {
		return nil, fmt.Errorf("passive recon requires a task context")
	}
	if sessionID <= 0 {
		return nil, fmt.Errorf("session_id must be positive")
	}
	if os != "" && os != "linux" && os != "darwin" && os != "windows" {
		return nil, fmt.Errorf("unsupported target os")
	}
	done, err := s.beginIntranetSessionOperation(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	defer done()
	sess, err := s.lookupTaskSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if os == "" {
		rec, e := s.sessStore.Get(ctx, sessionID)
		if e != nil {
			return nil, fmt.Errorf("cannot read session platform")
		}
		os = reconTargetOS(rec)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	outputs, commandErrors := map[string]string{}, map[string]string{}
	for _, command := range passiveReconCommands(os) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stdout, _, err := sess.Exec(ctx, command.command, 15*time.Second)
		if err != nil {
			if sessionAuthorizationFailed(err) || ctx.Err() != nil {
				return nil, err
			}
			commandErrors[command.key] = err.Error()
			continue
		}
		if len(stdout) > 1<<20 {
			stdout = stdout[:1<<20]
			commandErrors[command.key] = "output truncated at 1 MiB"
		}
		outputs[command.key] = stdout
	}
	if len(outputs) == 0 {
		return nil, fmt.Errorf("passive recon failed: no command observations were collected")
	}
	report := &recon.ReconReport{NICs: recon.ParseNICsAuto(outputs["nics"]), Routes: recon.ParseRoutesAuto(outputs["routes"]), Neighbors: recon.ParseNeighbors(outputs["neighbors"]), HostsEntries: recon.ParseHosts(outputs["hosts"])}
	report.Listening, report.Peers = recon.ParseConnTable(outputs["conns"])
	if os == "darwin" {
		report.NICs = recon.ParseBSDIfconfig(outputs["nics"])
		report.Routes = recon.ParseBSDRoutes(outputs["routes"])
		report.Listening, report.Peers = recon.ParseBSDConnTable(outputs["conns"])
	}
	if len(report.NICs)+len(report.Routes)+len(report.Neighbors)+len(report.HostsEntries)+len(report.Listening)+len(report.Peers) == 0 {
		return nil, fmt.Errorf("passive recon failed: command output contained no recognized observations")
	}
	inferences := recon.Infer(report)
	assetIDs, summary, assetErrors := s.reconInsertAssets(ctx, ri.TaskID, sessionID, report)
	factID := s.reconRecordFact(ri, sessionID, report, inferences, assetIDs)
	s.sessStore.Touch(ctx, sessionID)
	return map[string]any{"report": report, "inferences": inferences, "summary": reconSummary(report, inferences), "assets": summary, "fact_id": factID, "command_errors": commandErrors, "asset_errors": assetErrors, "partial": len(commandErrors) > 0 || len(assetErrors) > 0}, nil
}

func (s *Server) footholdReconSession(w http.ResponseWriter, r *http.Request) {
	taskID, err := s.intranetWorkspaceScope(r, true)
	if err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	id, err := footholdID(r)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := s.intranetSessionScope(r, id); err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	var req struct {
		OS string `json:"os"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	task, ok := s.m.Task(strconv.FormatInt(taskID, 10))
	if !ok {
		writeErr(w, 404, "task unavailable")
		return
	}
	ctx := agent.WithRunInfo(r.Context(), agent.RunInfo{TaskID: taskID, ExplorationID: task.ExpID})
	ctx = intercept.WithTargetScope(ctx, task.targetScope(intercept.DefaultTargetWaitBound))
	out, err := s.runSessionRecon(ctx, id, req.OS)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// reconSummary 给模型的一句话摘要。
func reconSummary(r *recon.ReconReport, inf []recon.Inference) string {
	static := 0
	for _, rt := range r.Routes {
		if rt.IsStatic {
			static++
		}
	}
	return fmt.Sprintf("网卡 %d / 路由 %d(静态 %d)/ 邻居 %d / hosts %d / 监听 %d / 已建立对端 %d;高价值推断 %d 条",
		len(r.NICs), len(r.Routes), static, len(r.Neighbors), len(r.HostsEntries),
		len(r.Listening), len(r.Peers), len(inf))
}

// reconInsertAssets 把侦察发现落资产库(best-effort):邻居/对端/hosts/本机 NIC 的
// 新 IP → ip 资产;监听端口 → 本机主 IP 上的 service 资产。返回锚定资产 id 列表、
// 摘要与错误(逐条错误不中断整体)。
func (s *Server) reconInsertAssets(ctx context.Context, taskID, sessionID int64, r *recon.ReconReport) ([]int64, string, []string) {
	if s.m.Assets() == nil || taskID <= 0 {
		return nil, "", nil
	}
	assets := s.m.Assets()
	ids, errs := []int64{}, []string{}
	addError := func(message string) {
		if len(errs) < 32 {
			errs = append(errs, message)
		}
	}
	addAnchor := func(id int64) {
		if len(ids) < 20 {
			ids = append(ids, id)
		}
	}
	seenIP := map[string]bool{}
	ipCount, serviceCount := 0, 0
	ipLimitReported := false
	addIP := func(ip string) {
		if !usableReconIP(ip) || seenIP[ip] {
			return
		}
		if len(seenIP) >= 1024 {
			if !ipLimitReported {
				addError("IP observations truncated after 1024 hosts")
				ipLimitReported = true
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		seenIP[ip] = true
		id, err := assets.UpsertIP(db.UpsertIPReq{IP: ip, TaskID: taskID})
		if err != nil {
			addError(fmt.Sprintf("ip %s: %v", ip, err))
			return
		}
		addAnchor(id)
		ipCount++
	}
	for _, nic := range r.NICs {
		if usableReconIP(nic.IP) {
			addIP(nic.IP)
		}
	}
	for _, neighbor := range r.Neighbors {
		addIP(neighbor.IP)
	}
	for _, peer := range r.Peers {
		addIP(peer.IP)
	}
	for _, host := range r.HostsEntries {
		addIP(host.IP)
	}
	seenService := map[string]bool{}
	for _, listener := range r.Listening {
		if ctx.Err() != nil {
			break
		}
		if listener.Port <= 0 || listener.Port > 65535 {
			continue
		}
		hostIP := reconListenerAssetIP(listener, r.NICs)
		if hostIP == "" {
			continue
		}
		key := fmt.Sprintf("%s:%s:%d", hostIP, listener.Proto, listener.Port)
		if seenService[key] {
			continue
		}
		if len(seenService) >= 256 {
			addError("service observations truncated after 256 listeners")
			break
		}
		seenService[key] = true
		// The base asset schema does not encode UDP separately. Retain the
		// protocol in the report instead of claiming a discovered TCP service.
		if listener.Proto != "tcp" {
			continue
		}
		name := recon.ServiceOf(listener.Port)
		if name == "" {
			name = fmt.Sprintf("unknown-%d", listener.Port)
		}
		id, err := assets.UpsertOtherService(db.UpsertOtherServiceReq{IP: hostIP, Port: listener.Port, ServiceName: name, TaskID: taskID})
		if err != nil {
			addError(fmt.Sprintf("service %s:%d: %v", hostIP, listener.Port, err))
			continue
		}
		addAnchor(id)
		serviceCount++
	}
	if err := ctx.Err(); err != nil {
		addError("asset persistence stopped: " + err.Error())
	} else if err := s.reconRegisterPendingScope(ctx, taskID, sessionID, seenIP); err != nil {
		addError("scope suggestions: " + err.Error())
	}
	return ids, fmt.Sprintf("Recorded %d IP assets and %d TCP service assets; UDP listeners remain observations in the report", ipCount, serviceCount), errs
}

// Loopback bindings remain report observations. Only an explicitly observed
// local address (or a wildcard mapped to an observed address) becomes an asset.
func reconListenerAssetIP(listener recon.Listener, nics []recon.NIC) string {
	bind := listener.BindAddress
	if bind == "" {
		return ""
	}
	address, err := netip.ParseAddr(bind)
	wildcard := bind == "*" || err == nil && address.IsUnspecified()
	if !wildcard && !usableReconIP(bind) {
		return ""
	}
	for _, nic := range nics {
		if !usableReconIP(nic.IP) {
			continue
		}
		local, err := netip.ParseAddr(nic.IP)
		if err != nil {
			continue
		}
		if wildcard {
			if bind == "*" || local.Unmap().Is4() == address.Unmap().Is4() {
				return nic.IP
			}
		} else if local.Unmap() == address.Unmap() {
			return nic.IP
		}
	}
	return ""
}

// reconRecordFact 把侦察报告与推断写进探索图(record_fact 同路径:fact 节点 +
// intent→yields 边)。非任务运行/图不可用则跳过(返回 0)。
func (s *Server) reconRecordFact(ri agent.RunInfo, sessionID int64, r *recon.ReconReport, inf []recon.Inference, anchors []int64) int64 {
	if ri.ExplorationID <= 0 || s.m.pg == nil {
		return 0
	}
	lines := []string{}
	for _, i := range inf {
		line := "· " + i.Summary
		if i.Detail != "" {
			line += " — " + i.Detail
		}
		lines = append(lines, line)
	}
	detail := reconSummary(r, inf)
	if len(lines) > 0 {
		detail += "\n高价值推断:\n" + strings.Join(lines, "\n")
	}
	payload := map[string]any{
		"summary":    fmt.Sprintf("session %d 内网被动侦察:%s", sessionID, reconSummary(r, inf)),
		"detail":     detail,
		"evidence":   "session_recon 被动命令包(ip addr/ip route/arp -a/hosts/netstat,只读)",
		"confidence": "observed",
	}
	store := s.m.pg.Exploration(ri.ExplorationID)
	id, err := store.AddNode(db.KindFact, payload, 5, "confirmed", "worker", anchors)
	if err != nil {
		return 0
	}
	if ri.IntentID > 0 {
		if node, nerr := store.GetNode(ri.IntentID); nerr == nil && node != nil && node.Kind == db.KindIntent {
			_ = store.Link(ri.IntentID, db.RelYields, id)
		}
	}
	return id
}

func (s *Server) seedPassiveReconTool() {
	tool := s.sessionReconTool()
	schema, _ := json.Marshal(tool.InputSchema())
	agents, _ := json.Marshal([]string{"worker"})
	if err := s.m.pg.SeedTool(tool.Name(), tool.Description(), schema, agents); err != nil {
		log.Printf("[tools] seed passive recon: %v", err)
	}
}
