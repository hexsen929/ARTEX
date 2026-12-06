package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/intercept"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type findingReviewDecision struct {
	FindingID         int64  `json:"finding_id"`
	Verdict           string `json:"verdict"`
	Reason            string `json:"reason"`
	RootCauseEvidence string `json:"root_cause_evidence"`
}
type findingReviewConclusion struct {
	Summary   string                  `json:"summary"`
	Decisions []findingReviewDecision `json:"decisions"`
}

func (s *Server) isHistoricalFindingReview(conv int64) (bool, error) {
	var exists bool
	err := s.m.pg.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_case_review_runs WHERE conversation_id=$1)`, conv).Scan(&exists)
	return exists, err
}

func (s *Server) toolCompleteFindingCaseReview() actool.CoreTool {
	decision := objSchema(map[string]any{
		"finding_id":          reviewIDParam("所选独立漏洞记录 ID"),
		"verdict":             map[string]any{"type": "string", "enum": []string{"independent", "merged", "suggested"}},
		"reason":              strParam("判断理由，引用已证据化的共同点或不同代码路径；仅类型、标题或资产相同不足以证明共同根因"),
		"root_cause_evidence": strParam("原始报告/证据中支持实际共同或不同根因的具体材料；suggested 须说明具体共同点、缺失的关键证据及已保存分组；没有具体共同点应判 independent")}, "finding_id", "verdict", "reason", "root_cause_evidence")
	return wrTool("complete_finding_case_review", "历史整理结束前提交每条所选记录的根因判断并验收：必须已读取全部记录，疑似必须已有待确认分组建议；归并只需已在活动文件夹中，统一报告可稍后补齐。验收失败不能宣布完成。", objSchema(map[string]any{"summary": strParam("整理结果总结"), "decisions": map[string]any{"type": "array", "items": decision}}, "summary", "decisions"), func(ctx context.Context, raw json.RawMessage) (actool.Result, error) {
		var a findingReviewConclusion
		if err := json.Unmarshal(raw, &a); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		conv := intercept.ConvIDFromContext(ctx)
		if err := s.saveFindingReviewConclusion(ctx, conv, a); err != nil {
			return actool.Errorf(err.Error()), nil
		}
		return actool.Text("历史整理验收通过；原始记录和报告保留，逐条根因判断已保存。"), nil
	})
}

func (s *Server) saveFindingReviewConclusion(ctx context.Context, conv int64, a findingReviewConclusion) error {
	if len(a.Summary) > 8000 || len(a.Decisions) > 100 {
		return db.ErrFindingCaseReviewScope
	}
	for _, d := range a.Decisions {
		if len(d.Reason) > 8000 || len(d.RootCauseEvidence) > 16000 {
			return db.ErrFindingCaseReviewScope
		}
	}
	if conv <= 0 {
		return errors.New("仅用于有上下文的历史整理会话")
	}
	return s.m.pg.WithEvidenceTx(db.WithFindingReviewScope(ctx, conv), func(tx *sql.Tx) error {
		var idsRaw, readsRaw json.RawMessage
		var state string
		if err := tx.QueryRow(`SELECT finding_ids,reviewed_ids,state FROM finding_case_review_runs WHERE conversation_id=$1 FOR UPDATE`, conv).Scan(&idsRaw, &readsRaw, &state); err != nil {
			return err
		}
		if state != "running" {
			return errors.New("整理会话未运行，不能提交验收")
		}
		var ids, reads []int64
		if err := json.Unmarshal(idsRaw, &ids); err != nil {
			return err
		}
		if err := json.Unmarshal(readsRaw, &reads); err != nil {
			return err
		}
		read := map[int64]bool{}
		for _, id := range reads {
			read[id] = true
		}
		decisions := map[int64]findingReviewDecision{}
		for _, d := range a.Decisions {
			if _, ok := decisions[d.FindingID]; ok {
				return errors.New("重复的判断编号")
			}
			decisions[d.FindingID] = d
		}
		if strings.TrimSpace(a.Summary) == "" || len(ids) != len(decisions) {
			return errors.New("须提供总结和覆盖全部所选记录的逐条判断")
		}
		for _, id := range ids {
			d, ok := decisions[id]
			if !ok || !read[id] {
				return fmt.Errorf("请先 get_finding_record 读取并判断所选记录 #%d", id)
			}
			if strings.TrimSpace(d.Reason) == "" || strings.TrimSpace(d.RootCauseEvidence) == "" {
				return fmt.Errorf("记录 #%d 缺少判断理由或根因证据", id)
			}
			var cid sql.NullInt64
			if err := tx.QueryRow(`SELECT m.case_id FROM findings f LEFT JOIN finding_case_members m ON m.finding_id=f.id WHERE f.id=$1`, id).Scan(&cid); err != nil {
				return err
			}
			switch d.Verdict {
			case "merged":
				if !cid.Valid {
					return fmt.Errorf("记录 #%d 尚未归并", id)
				}
			case "suggested":
				var pending bool
				if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM finding_case_suggestions s
                    JOIN finding_case_suggestion_members sm ON sm.suggestion_id=s.id
                    WHERE s.state='pending' AND sm.finding_id=$1)`, id).Scan(&pending); err != nil {
					return err
				}
				if !pending {
					return fmt.Errorf("记录 #%d 须先保存待确认建议", id)
				}
			case "independent":
				if cid.Valid {
					return fmt.Errorf("记录 #%d 已在文件夹中，不能声明为独立", id)
				}
			default:
				return errors.New("无效判断类型")
			}
			if cid.Valid {
				var active bool
				if err := tx.QueryRow(`SELECT active FROM finding_cases WHERE id=$1 FOR SHARE`, cid.Int64).Scan(&active); err != nil {
					return err
				}
				if !active {
					return fmt.Errorf("文件夹 #%d 已关闭", cid.Int64)
				}
			}
		}
		raw, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE finding_case_review_runs SET conclusion=$2 WHERE conversation_id=$1`, conv, string(raw))
		return err
	})
}

func (s *Server) validateFindingReviewCompletion(conv int64) error {
	row, err := s.m.pg.ValidateFindingCaseReview(context.Background(), conv)
	if err != nil {
		return err
	}
	var conclusion findingReviewConclusion
	if json.Unmarshal(row.Conclusion, &conclusion) != nil || len(conclusion.Decisions) != len(row.FindingIDs) || len(conclusion.Decisions) == 0 {
		return errors.New("review did not submit a complete per-record conclusion")
	}
	return nil
}
func reviewIDParam(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func (s *Server) findingCaseTools() []actool.CoreTool {
	props := map[string]any{"finding_id": reviewIDParam("独立 findings 记录 ID，不是探索节点 ID"), "finding_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "独立漏洞记录 ID 列表"}, "task_id": reviewIDParam("同一来源任务 ID"), "case_id": reviewIDParam("归并组 ID"), "version": reviewIDParam("get_finding_case 实际读取的 version"), "page": reviewIDParam("分页，从1开始，每页20条"), "title": strParam("同一实际缺陷的名称"), "reason": strParam("具体证据与归并理由，不能仅类型相同"), "report": strParam("全部成员证据的完整统一 Markdown 报告"), "severity": strParam("critical|high|medium|low"), "severity_reason": strParam("基于已验证影响的评级依据，不直接取最高等级")}
	specs := []struct {
		name, desc string
		required   []string
	}{
		{"search_finding_duplicates", "只读检索同任务候选摘要与资产，按分数排序并返回 score、tier、hit_reasons：strong=同漏洞类型且资产重叠，weak=未同时具备同漏洞类型和资产重叠，请结合 hit_reasons 核对，仅作参考。等级不同也可能重复。支持分页，按需读取详情。", []string{"finding_id"}},
		{"get_finding_record", "读取独立漏洞完整原始证据和报告，返回探索节点编号以便追溯执行记录。", []string{"finding_id"}},
		{"merge_finding_records", "证据明确证明同一缺陷时归并；保留所有原始记录。不跨任务、不改变原评级，不可绕过人工否决。", []string{"task_id", "finding_ids", "title", "reason"}},
		{"suggest_finding_merge", "证据存在具体共同点但缺少关键证据时，提交一个疑似重复分组（2..20 条同任务记录，一次覆盖全部疑似成员，不要拆成两两建议），待人工确认；不是自动合并。仅类型/资产相同不应提交。", []string{"task_id", "finding_ids", "title", "reason"}},
		{"get_finding_case", "读取归并组和成员分页。先记录version，再读取成员的原报告、证据及流量；版本变化必须重新读取。", []string{"case_id"}},
		{"update_finding_case_report", "保存统一报告及评级理由，version必须来自实际读取。保留各条原报告，不新建漏洞。", []string{"case_id", "version", "title", "report", "severity", "severity_reason"}},
	}
	out := []actool.CoreTool{}
	for _, spec := range specs {
		spec := spec
		handler := func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a findingCaseRequest
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			v, err := s.performFindingCaseTool(ctx, spec.name, a)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			raw, _ := json.Marshal(v)
			return actool.Text(string(raw)), nil
		}
		schemaProps := map[string]any{}
		for _, key := range spec.required {
			schemaProps[key] = props[key]
		}
		if spec.name == "search_finding_duplicates" || spec.name == "get_finding_case" {
			schemaProps["page"] = props["page"]
		}
		schema := objSchema(schemaProps, spec.required...)
		if strings.HasPrefix(spec.name, "get_") || strings.HasPrefix(spec.name, "search_") {
			out = append(out, roTool(spec.name, spec.desc, schema, handler))
		} else {
			out = append(out, wrTool(spec.name, spec.desc, schema, handler))
		}
	}
	out = append(out, s.toolCompleteFindingCaseReview())
	return out
}
func (s *Server) performFindingCaseTool(ctx context.Context, name string, a findingCaseRequest) (any, error) {
	if err := s.checkCaseReviewScope(ctx, name, a); err != nil {
		return nil, err
	}
	fid := parseProfileID(a.FindingID)
	cid := parseProfileID(a.CaseID)
	page := a.Page
	if page < 1 {
		page = 1
	}
	switch name {
	case "search_finding_duplicates":
		scope, err := s.historicalFindingReviewSelection(ctx)
		if err != nil {
			return nil, err
		}
		var scopes [][]int64
		if scope != nil {
			scopes = append(scopes, scope)
		}
		items, total, strongTotal, err := s.m.pg.FindingCaseCandidates(fid, page, 20, scopes...)
		return map[string]any{"items": items, "total": total, "strong_total": strongTotal, "page": page, "page_size": 20,
			"note": "按分数排序；weak 表示未同时具备同漏洞类型和资产重叠，请结合 hit_reasons 核对，仅作参考，通常不应据此建议归并"}, err
	case "get_finding_record":
		f, err := s.m.pg.GetFinding(fid)
		if err != nil {
			return nil, err
		}
		if f == nil {
			return nil, errors.New("漏洞不存在")
		}
		dto := s.caseFindingDTO(f)
		cid, err := s.m.pg.FindingCaseID(f.ID)
		if err != nil {
			return nil, err
		}
		_ = cid
		if conv := intercept.ConvIDFromContext(ctx); conv > 0 {
			if err := s.m.pg.WithEvidenceTx(ctx, func(tx *sql.Tx) error {
				_, err := tx.Exec(`UPDATE finding_case_review_runs SET reviewed_ids=CASE WHEN reviewed_ids @> jsonb_build_array($2::bigint) THEN reviewed_ids ELSE reviewed_ids || jsonb_build_array($2::bigint) END WHERE conversation_id=$1 AND finding_ids @> jsonb_build_array($2::bigint)`, conv, f.ID)
				return err
			}); err != nil {
				return nil, err
			}
		}
		return map[string]any{"finding": dto, "finding_node_id": f.NodeID}, nil
	case "merge_finding_records":
		id, err := s.m.pg.MergeFindingCase(ctx, parseProfileID(a.TaskID), a.ids(), a.Title, a.Reason, "reporter")
		return map[string]string{"case_id": i64s(id)}, err
	case "suggest_finding_merge":
		ids := a.ids()
		if len(ids) < 2 || len(ids) > 20 {
			return nil, errors.New("疑似重复分组需要2至20条记录")
		}
		id, err := s.m.pg.SuggestFindingCase(ctx, parseProfileID(a.TaskID), ids, a.Title, a.Reason)
		return map[string]any{"suggestion_id": i64s(id), "finding_ids": ids}, err
	case "get_finding_case":
		c, err := s.m.pg.GetFindingCase(cid)
		if err != nil {
			return nil, err
		}
		if c == nil {
			return nil, errors.New("漏洞组不存在")
		}
		fs, total, err := s.m.pg.FindingCaseMembers(cid, page, 20)
		members := []FindingDTO{}
		for _, f := range fs {
			members = append(members, s.caseFindingDTO(f))
		}
		return map[string]any{"case": c, "members": members, "total": total, "page": page, "page_size": 20}, err
	case "update_finding_case_report":

		err := s.m.pg.UpdateFindingCaseReport(ctx, cid, a.Version, a.Title, a.Report, a.Severity, a.SeverityReason)
		return map[string]bool{"ok": err == nil}, err
	}
	return nil, errors.New("未知归并工具")
}

func (s *Server) historicalFindingReviewSelection(ctx context.Context) ([]int64, error) {
	row, err := s.m.pg.FindingCaseReview(ctx, intercept.ConvIDFromContext(ctx))
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, errors.New("case review tools require an explicit selection")
	}
	return row.FindingIDs, nil
}
func (s *Server) checkCaseReviewScope(ctx context.Context, name string, a findingCaseRequest) error {
	conv := intercept.ConvIDFromContext(ctx)
	// The read tool is also bindable to normal task agents. Historical reviews
	// keep their sealed selection; other callers must carry a task attribution
	// and use the same provenance check as the existing evidence readers.
	historical := false
	if conv > 0 {
		var err error
		historical, err = s.isHistoricalFindingReview(conv)
		if err != nil {
			return err
		}
	}
	if !historical {
		if name != "get_finding_record" {
			return errors.New("finding case review tools require an explicit historical review session")
		}
		if agent.RunInfoFrom(ctx).TaskID <= 0 {
			return errors.New("get_finding_record requires a task context or an explicit historical review session")
		}
		return s.agentFindingTrafficAccess(ctx, parseProfileID(a.FindingID), false)
	}
	row, err := s.m.pg.ValidateFindingCaseReview(ctx, conv)
	if err != nil {
		return err
	}
	if string(row.Conclusion) != "{}" {
		return errors.New("review conclusion is sealed")
	}
	allowed := map[int64]bool{}
	for _, id := range row.FindingIDs {
		allowed[id] = true
	}
	check := func(ids []int64) error {
		for _, id := range ids {
			if !allowed[id] {
				return errors.New("review cannot access an unselected finding")
			}
		}
		return nil
	}
	switch name {
	case "get_finding_record", "search_finding_duplicates":
		return check([]int64{parseProfileID(a.FindingID)})
	case "merge_finding_records", "suggest_finding_merge":
		if parseProfileID(a.TaskID) != row.TaskID {
			return db.ErrFindingCaseReviewScope
		}
		if err := check(a.ids()); err != nil {
			return err
		}
		// Existing folders are expanded by merge; require every member to be selected.
		for _, id := range a.ids() {
			cid, err := s.m.pg.FindingCaseID(id)
			if err != nil {
				return err
			}
			if cid > 0 {
				members, _, err := s.m.pg.FindingCaseMembers(cid, 1, 101)
				if err != nil {
					return err
				}
				ids := []int64{}
				for _, m := range members {
					ids = append(ids, m.ID)
				}
				if err := check(ids); err != nil {
					return err
				}
			}
		}
	case "get_finding_case", "update_finding_case_report":
		members, total, err := s.m.pg.FindingCaseMembers(parseProfileID(a.CaseID), 1, 101)
		if err != nil {
			return err
		}
		if total == 0 || total > 100 {
			return db.ErrFindingCaseReviewScope
		}
		ids := []int64{}
		for _, m := range members {
			ids = append(ids, m.ID)
		}
		return check(ids)
	}
	return nil
}
func (s *Server) seedFindingCaseReviewTools() {
	for _, tool := range s.findingCaseTools() {
		schema, _ := json.Marshal(tool.InputSchema())
		_ = s.m.pg.SeedTool(tool.Name(), tool.Description(), schema, json.RawMessage(`["reporter"]`))
	}
}
func (s *Server) startFindingCaseReviewWorker() {
	if s.m.pg == nil {
		return
	}
	// One app owns a database. Interrupted runs are terminal, never replayed.
	_, _ = s.m.pg.Exec(`UPDATE finding_case_review_runs SET state='failed',error='Service restarted; start a new review',updated_at=now() WHERE state='running'`)
	s.reviewWG.Add(1)
	go func() {
		defer s.reviewWG.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-ticker.C:
				s.runNextFindingCaseReview()
			}
		}
	}()
}
func (s *Server) runNextFindingCaseReview() {
	var claimed int64
	defer func() {
		if recover() != nil && claimed > 0 {
			_ = s.m.pg.FinishFindingCaseReview(context.Background(), claimed, "failed", "Review failed unexpectedly")
		}
	}()
	if s.ctx.Err() != nil {
		return
	}
	role, err := s.m.pg.GetAgentByKey("reporter")
	if err != nil || role == nil || !role.Enabled {
		return
	}
	probe := &db.Conversation{AgentKey: "reporter"}
	if s.resolveChatAgent(probe) == nil {
		return
	}
	row, err := s.m.pg.ClaimFindingCaseReview(s.ctx)
	if err != nil || row == nil {
		return
	}
	claimed = row.ConversationID
	c, err := s.m.pg.GetConversation(row.ConversationID)
	if err != nil || c == nil {
		_ = s.m.pg.FinishFindingCaseReview(context.Background(), row.ConversationID, "failed", "Conversation unavailable")
		return
	}
	key := s.convBusyKey(c.ID)
	s.chatMu.Lock()
	busy := s.chatBusy[key]
	if !busy {
		s.chatBusy[key] = true
	}
	s.chatMu.Unlock()
	if busy {
		_ = s.m.pg.FinishFindingCaseReview(context.Background(), c.ID, "failed", "Conversation busy")
		return
	}
	ids, _ := json.Marshal(row.FindingIDs)
	message := fmt.Sprintf("Review only the saved findings selected by the operator: finding_ids=%s, task_id=%d. Read each record with get_finding_record. Group only a demonstrated common root cause; save one pending suggestion when specific shared evidence exists but confirmation is missing. Otherwise leave independent. Respect human vetoes. Preserve original reports, severity, verification and evidence. Do not contact targets. Submit complete_finding_case_review with a decision and concrete root-cause evidence for every selected record before finishing. A unified report can be added to a case without changing original findings.", ids, row.TaskID)
	_, _ = s.m.pg.AppendConvActivity(c.ID, db.Activity{Worker: c.AgentKey, Kind: "user", Summary: "Review selected saved findings", Detail: message})
	s.runConversationSync(c, message, key)
}
func (s *Server) prepareFindingCaseReviewTurn(ctx context.Context, c *db.Conversation) (context.Context, func(string, string), error) {
	row, err := s.m.pg.FindingCaseReview(ctx, c.ID)
	if err != nil {
		return ctx, nil, err
	}
	if row == nil {
		return ctx, nil, nil
	}
	if row.State != "running" {
		return ctx, nil, errors.New("review is queued or terminal; start a new review")
	}
	ctx = db.WithFindingReviewScope(ctx, c.ID)
	tools := s.findingCaseTools()
	// DB binding filtering remains native; restricted Chat assembles no other tools.
	return agent.WithChatToolSubset(ctx, tools), func(status, reason string) {
		if status == "completed" {
			if err := s.validateFindingReviewCompletion(c.ID); err == nil {
				status = "done"
			} else {
				status, reason = "failed", err.Error()
			}
		} else {
			status = "failed"
		}
		if ctx.Err() != nil {
			status, reason = "stopped", "Review stopped or server shut down"
		}
		save, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.m.pg.FinishFindingCaseReview(save, c.ID, status, reason)
	}, nil
}
func (s *Server) queueFindingCaseReview(w http.ResponseWriter, r *http.Request) {
	var input findingCaseRequest
	if !reportDecode(w, r, &input) {
		return
	}
	task := parseProfileID(input.TaskID)
	if !caseTaskContext(w, r, task) {
		return
	}
	row, err := s.m.pg.CreateFindingCaseReview(r.Context(), task, input.ids())
	if err != nil {
		caseHTTPError(w, err)
		return
	}
	writeJSON(w, 202, row)
}
func (s *Server) listFindingCaseReviews(w http.ResponseWriter, r *http.Request) {
	task, _ := strconv.ParseInt(r.URL.Query().Get("task_id"), 10, 64)
	rows, err := s.m.pg.QueryContext(r.Context(), `SELECT conversation_id FROM finding_case_review_runs WHERE $1::bigint=0 OR task_id=$1 ORDER BY conversation_id DESC LIMIT 50`, task)
	if err != nil {
		writeErr(w, 503, "Cannot load reviews")
		return
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		writeErr(w, 503, "Cannot load reviews")
		return
	}
	items := []*db.FindingCaseReview{}
	for _, id := range ids {
		row, e := s.m.pg.FindingCaseReview(r.Context(), id)
		if e != nil {
			writeErr(w, 503, "Cannot load reviews")
			return
		}
		items = append(items, row)
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) stopFindingCaseReview(w http.ResponseWriter, r *http.Request) {
	conv, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || conv < 1 {
		writeErr(w, 400, "Invalid review ID")
		return
	}
	row, err := s.m.pg.FindingCaseReview(r.Context(), conv)
	if err != nil || row == nil {
		writeErr(w, 404, "Review not found")
		return
	}
	if err = s.m.pg.FinishFindingCaseReview(r.Context(), conv, "stopped", "Stopped by operator"); err != nil {
		writeErr(w, 503, "Could not stop review")
		return
	}
	s.chatMu.Lock()
	cancel := s.chatCancel[s.convBusyKey(conv)]
	s.chatMu.Unlock()
	if cancel != nil {
		cancel(agent.AbortChatStoppedByUser)
	}
	writeJSON(w, 200, map[string]bool{"stopped": true})
}
