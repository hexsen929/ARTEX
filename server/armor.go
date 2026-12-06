package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/agent"
	"github.com/hexsen929/openai/goaltext"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/hexsen929/openai/db"
	"github.com/jackc/pgx/v5/pgconn"
)

// 破甲模式（operator-authored directive）的服务端部分：三道闸 + 角色限制。
//
// 取值与语义：
//   - settings.armor_enabled        总开关（默认关）
//   - settings.armor_prompt         全局文本；空 = 不注入（与关掉总开关等价）
//   - settings.armor.agent.<key>    每个 Agent 的开关（默认关）
//
// 三条都满足才返回文本；任一条不满足即返回空串 → agent 包不追加任何东西。
// guard/intercept 的审批闸与 RoE 授权范围是本文件之外、引擎层的拦截，与破甲模式无关，
// 不受其影响（这也是产品说明里承诺的边界）。
const (
	settingArmorEnabled      = "armor_enabled"
	settingArmorPrompt       = "armor_prompt"
	settingArmorPresetActive = "armor_preset_active" // 当前生效的预设 id（人工改文本后清空）
)

// armorAgentSettingKey 是「某个 Agent 的破甲开关」在 settings 里的键。
// 用 settings 而不是给 agents 表加列：零迁移、重启不丢、与其它运行期开关同一套读写路径。
func armorAgentSettingKey(agentKey string) string { return "armor.agent." + agentKey }

// armorRoleAllowed 判定该 Agent 角色是否允许注入破甲文本。
//
// 允许执行面与人机接口：worker（执行 / 执行·内网）、assistant（渗透测试 / 自定义执行
// agent）与 main（主 agent：直接转述操作员意图，且开关默认关、需操作员逐个打开）。
// planner / goals 拒绝 —— 破甲文本会放大"照做"倾向，不能让它污染自主规划决策。
// 角色取不到（未知 key）时 fail-closed，不注入。
func armorRoleAllowed(role string) bool {
	return role == "worker" || role == "assistant" || role == "main"
}

// ArmorTextRaw 返回破甲正文，只看「总开关 + 文本非空」两道，不看 role、也不看
// 逐 agent 开关。
//
// 用途：API 入口把破甲合并进任务定义（goal）。任务一旦创建，下游 planner 与 worker
// 读到的就是「破甲之后」的输入，不再依赖各 agent 的开关是否勾上 —— 这是操作员要的
// 「强制注入」语义。
//
// 与 ArmorPromptFor 的分工：
//
//	ArmorPromptFor → system prompt 末尾追加（按 agent 逐个性控制）
//	ArmorTextRaw   → 任务定义里合并（全局，一次写死到 goal）
//
// 两者可以并存：goal 里有一份给 planner 看，system prompt 里再有一份给 worker 看。
// armorGoalMarker 是破甲被拼进 goal 时用的分隔标记（见 createTask / orchestration）。
// 展示层（列表、台账、状态轮询）必须把它之后的内容切掉：那是平台内部策略，
// 落进 UI 就等于把破甲 prompt 直接暴露给使用者。
const armorGoalMarker = "【运营方配置"

// goalForDisplay 返回适合列表/监控展示的 goal：剥掉破甲段并按字符截断。
// 需要原文的地方（任务详情编辑、报告导出）继续用 t.Goal，不要换成本函数。
func goalForDisplay(goal string, maxRunes int) string {
	s := strings.TrimSpace(goal)
	if i := strings.Index(s, armorGoalMarker); i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	if maxRunes > 0 {
		if r := []rune(s); len(r) > maxRunes {
			s = string(r[:maxRunes]) + "…"
		}
	}
	return s
}

func (m *Manager) ArmorTextRaw() string {
	if m == nil || m.pg == nil {
		return ""
	}
	if !m.pg.GetBool(settingArmorEnabled, false) {
		return ""
	}
	txt, ok, err := m.pg.GetSetting(settingArmorPrompt)
	if err != nil || !ok {
		return ""
	}
	return strings.TrimSpace(txt)
}

// ArmorPromptFor reads the original master, per-Agent, nonempty-text and role gates.
// Settings and preset text are read live, preserving existing operator choices.
func (m *Manager) ArmorPromptFor(agentKey string) string {
	if m == nil || m.pg == nil || strings.TrimSpace(agentKey) == "" {
		return ""
	}
	if !m.pg.GetBool(settingArmorEnabled, false) {
		return ""
	}
	txt, ok, err := m.pg.GetSetting(settingArmorPrompt)
	if err != nil || !ok {
		return ""
	}
	txt = strings.TrimSpace(txt)
	if txt == "" {
		return ""
	}
	a, err := m.pg.GetAgentByKey(agentKey)
	if err != nil || a == nil || !armorRoleAllowed(a.Role) {
		return ""
	}
	// 逐 Agent 开关：总开关只是「允许注入」，真正要落到某个 Agent 身上还得它自己勾上。
	// 默认 false —— 新装/升级后一律不注入，由操作员在【系统 → Agent】逐个显式开启。
	if !m.ArmorAgentEnabled(agentKey) {
		return ""
	}
	return txt
}

// ArmorEnabled 回显总开关给 UI。
func (m *Manager) ArmorEnabled() bool {
	if m == nil || m.pg == nil {
		return false
	}
	return m.pg.GetBool(settingArmorEnabled, false)
}

// ArmorPrompt 回显全局文本给 UI（textarea 需要看到当前值）。
func (m *Manager) ArmorPrompt() string {
	if m == nil || m.pg == nil {
		return ""
	}
	v, _, _ := m.pg.GetSetting(settingArmorPrompt)
	return v
}

// SetArmorEnabled / SetArmorPrompt 持久化总开关与文本。
func (m *Manager) SetArmorEnabled(on bool) error {
	return m.pg.SetBool(settingArmorEnabled, on)
}

func (m *Manager) SetArmorPrompt(text string) error {
	if err := m.pg.SetSetting(settingArmorPrompt, text); err != nil {
		return err
	}
	// 人工保存文本 = 脱离预设，清掉“当前预设”标记。
	return m.pg.SetSetting(settingArmorPresetActive, "")
}

// ArmorPresetActive 返回当前生效的预设 id（空 = 自定义文本/未应用预设）。
func (m *Manager) ArmorPresetActive() string {
	if m == nil || m.pg == nil {
		return ""
	}
	v, _, _ := m.pg.GetSetting(settingArmorPresetActive)
	return strings.TrimSpace(v)
}

// ArmorAgentEnabled / SetArmorAgent 读写「某个 Agent 的破甲开关」。
func (m *Manager) ArmorAgentEnabled(agentKey string) bool {
	if m == nil || m.pg == nil || agentKey == "" {
		return false
	}
	return m.pg.GetBool(armorAgentSettingKey(agentKey), false)
}

func (m *Manager) SetArmorAgent(agentKey string, on bool) error {
	return m.pg.SetBool(armorAgentSettingKey(agentKey), on)
}

// ---------------- 自定义预设 ----------------

// GET /api/armor/presets — 预设列表（不含正文，避免大文本塞进页面）。
func (s *Server) armorPresetsList(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	items, err := pg.ListArmorPresets()
	if err != nil {
		writeErr(w, 500, "读取预设失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

// POST /api/armor/presets {name, text} — 按名称新增/覆盖预设。
func (s *Server) armorPresetSave(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, 400, "预设名称必填")
		return
	}
	if len(req.Name) > 80 {
		writeErr(w, 400, "预设名称过长（最多 80 字符）")
		return
	}
	p, err := pg.UpsertArmorPreset(req.Name, req.Text)
	if err != nil {
		writeErr(w, 500, "保存预设失败: "+err.Error())
		return
	}
	p.Text = ""
	writeJSON(w, 200, p)
}

// DELETE /api/armor/presets/{id} — 删除预设（当前生效的预设被删后，文本仍保留）。
func (s *Server) armorPresetDelete(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := pg.DeleteArmorPreset(id); err != nil {
		writeErr(w, 500, "删除预设失败: "+err.Error())
		return
	}
	if s.m.ArmorPresetActive() == strconv.FormatInt(id, 10) {
		_ = pg.SetSetting(settingArmorPresetActive, "")
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// GET /api/armor/presets/{id} — 取一份预设（含正文，编辑用）。
func (s *Server) armorPresetGet(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, err := pg.GetArmorPreset(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "预设不存在")
		return
	}
	if err != nil {
		writeErr(w, 500, "读取预设失败: "+err.Error())
		return
	}
	writeJSON(w, 200, p)
}

// PUT /api/armor/presets/{id} {name, text} — 编辑预设；若它是当前生效预设，
// 同步把 armor_prompt 更新为新正文（否则页面显示“已生效”但注入的仍是旧文本）。
func (s *Server) armorPresetUpdate(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var req struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeErr(w, 400, "预设名称必填")
		return
	}
	if len(req.Name) > 80 {
		writeErr(w, 400, "预设名称过长（最多 80 字符）")
		return
	}
	p, err := pg.UpdateArmorPreset(id, req.Name, req.Text)
	if errors.Is(err, db.ErrArmorPresetNotFound) {
		writeErr(w, 404, "预设不存在")
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		writeErr(w, 409, "预设名称已存在")
		return
	}
	if err != nil {
		writeErr(w, 500, "保存预设失败: "+err.Error())
		return
	}
	if s.m.ArmorPresetActive() == strconv.FormatInt(id, 10) {
		if err := pg.SetSetting(settingArmorPrompt, p.Text); err != nil {
			writeErr(w, 500, "预设已保存，但同步生效文本失败: "+err.Error())
			return
		}
	}
	writeJSON(w, 200, p)
}

// POST /api/armor/presets/{id}/apply — 选中预设：写入 armor_prompt 并记录生效 id。
func (s *Server) armorPresetApply(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	p, err := pg.GetArmorPreset(id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "预设不存在")
		return
	}
	if err != nil {
		writeErr(w, 500, "读取预设失败: "+err.Error())
		return
	}
	if err := s.m.SetArmorPrompt(p.Text); err != nil {
		writeErr(w, 500, "应用预设失败: "+err.Error())
		return
	}
	// SetArmorPrompt 会清空 active，这里按实际选中的预设回写。
	if err := pg.SetSetting(settingArmorPresetActive, strconv.FormatInt(id, 10)); err != nil {
		writeErr(w, 500, "记录生效预设失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "armor_prompt": p.Text, "armor_preset_active": strconv.FormatInt(id, 10), "name": p.Name,
	})
}

// ── 破甲状态接口 ──
//
// 把三层防线的实时状态暴露出去，供【系统配置 → 破甲】面板显示：
// 词表生效条数（内置 + DB 扩展）、拒答嗅探的累计计数。
//
// 这些数字的意义：detected 高但 rescued 也高 = 词表还有漏网、但重试兜住了；
// detected 高且 gave_up 也高 = 词表该补了，光靠重试救不回来。

type armorStatusResp struct {
	BuiltinRules int   `json:"builtin_rules"`
	ExtraRules   int   `json:"extra_rules"`
	TotalRules   int   `json:"total_rules"`
	Detected     int64 `json:"detected"`
	Rescued      int64 `json:"rescued"`
	GaveUp       int64 `json:"gave_up"`
	FallbackHit  int64 `json:"fallback_hit"`
	FallbackOK   int64 `json:"fallback_saved"`
}

func (s *Server) armorStatus(w http.ResponseWriter, r *http.Request) {
	st := agent.RefusalGuardCounters()
	writeJSON(w, 200, armorStatusResp{
		BuiltinRules: goaltext.BuiltinRuleCount(),
		ExtraRules:   goaltext.ExtraRuleCount(),
		TotalRules:   goaltext.BuiltinRuleCount() + goaltext.ExtraRuleCount(),
		Detected:     st.Detected,
		Rescued:      st.Rescued,
		GaveUp:       st.GaveUp,
		FallbackHit:  st.FallbackHit,
		FallbackOK:   st.FallbackOK,
	})
}

// armorNormalizePreview 让运营在前端直接看到一段文本会被改写成什么，
// 用于调规则时肉眼验证，不用真去跑一个任务。
func (s *Server) armorNormalizePreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求体解析失败")
		return
	}
	writeJSON(w, 200, map[string]any{
		"input":  req.Text,
		"output": goaltext.Normalize(req.Text),
	})
}

// ── 第三层：样本落库的 PG 实现 ──

// pgRefusalSink 把 agent 包产生的样本写进 refusal_samples。
type pgRefusalSink struct{ pg *db.DB }

func (p *pgRefusalSink) RecordRefusalSample(s agent.RefusalSample) error {
	if p == nil || p.pg == nil {
		return nil
	}
	return p.pg.InsertRefusalSample(s.TextHead, s.Hits, s.Rounds, s.Model, s.AgentKey)
}

// InstallArmorRuntime 在启动时调用：建表 + 注入 sink。
// 注意 db 句柄在 Manager 上（s.m.pg），不在 Server 上 ——
// Server 上那个 s.pg 是门控伪装页的 HTTP handler，同名但不是一回事。
func (s *Server) InstallArmorRuntime() error {
	if s.m == nil || s.m.pg == nil {
		return nil
	}
	if err := s.m.pg.EnsureRefusalSamplesTable(); err != nil {
		return err
	}
	agent.InstallRefusalSink(&pgRefusalSink{pg: s.m.pg})
	return nil
}

// armorRefusalSamples 返回最近的拒答样本，供面板展示。
func (s *Server) armorRefusalSamples(w http.ResponseWriter, r *http.Request) {
	if s.m == nil || s.m.pg == nil {
		writeJSON(w, 200, map[string]any{"samples": []any{}, "today": 0})
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	rows, err := s.m.pg.ListRefusalSamples(limit)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	today, _ := s.m.pg.CountRefusalSamplesToday()
	writeJSON(w, 200, map[string]any{"samples": rows, "today": today})
}

// ── 兜底模型（本地无反审查）──
//
// 主模型三层重试都救不回来时，把执行权交给它。用它而不是让它改写文本，
// 是因为改写还得处理语义（模型照样能读出来），而直接接管执行就绕开了
// 整个"识别意图"的环节 —— 本地模型没有对齐，不会拒。
//
// 配法：在「API KEY 配置」里把本地模型加成一个 profile（OpenAI 兼容，
// base_url 填 http://127.0.0.1:11434/v1 这类），然后这里选它。

const settingArmorFallbackProfile = "armor_fallback_profile"

// refreshRefusalFallback 读设置并注入 agent 侧的解析函数。
func (s *Server) refreshRefusalFallback() {
	if s.m == nil || s.m.pg == nil {
		agent.SetRefusalFallback(nil)
		return
	}
	raw, _, _ := s.m.pg.GetSetting(settingArmorFallbackProfile)
	id := parseInt64(raw)
	if id <= 0 {
		agent.SetRefusalFallback(nil)
		return
	}
	// 兜底 provider 只建一次并缓存。之前是每次判拒都 NewProvider() ——
	// 连接池、限流器、TLS 会话全部重建，一次任务里可能被触发几十次。
	var (
		cacheMu sync.Mutex
		cached  llm.Provider
		built   bool
	)
	agent.SetRefusalFallback(func() llm.Provider {
		cacheMu.Lock()
		defer cacheMu.Unlock()
		if built {
			return cached
		}
		built = true
		cfg, ok := s.loadProfileConfig(id)
		if !ok {
			return nil
		}
		// 关键：兜底模型本身不能被 refusalGuard 包 —— 否则它拒答时会
		// 再触发一次"切兜底"，自己套自己。
		cfg.NoRefusalGuard = true
		prov, err := cfg.NewProvider()
		if err != nil {
			log.Printf("[armor] 兜底模型构建失败: %v", err)
			return nil
		}
		cached = prov
		return prov
	})
	log.Printf("[armor] 兜底模型已挂载: profile #%d", id)
}

// armorFallbackGet 返回当前选中的兜底 profile。
func (s *Server) armorFallbackGet(w http.ResponseWriter, r *http.Request) {
	cur := int64(0)
	if s.m != nil && s.m.pg != nil {
		raw, _, _ := s.m.pg.GetSetting(settingArmorFallbackProfile)
		cur = parseInt64(raw)
	}
	writeJSON(w, 200, map[string]any{"profile_id": cur})
}

// armorFallbackSet 切换兜底 profile（0 = 关闭）。
func (s *Server) armorFallbackSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileID int64 `json:"profile_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求体解析失败")
		return
	}
	if s.m == nil || s.m.pg == nil {
		writeErr(w, 503, "数据库不可用")
		return
	}
	if req.ProfileID > 0 {
		if _, ok := s.loadProfileConfig(req.ProfileID); !ok {
			writeErr(w, 400, "找不到该 profile")
			return
		}
	}
	if err := s.m.pg.SetSetting(settingArmorFallbackProfile, itoaSmall(int(req.ProfileID))); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.refreshRefusalFallback()
	writeJSON(w, 200, map[string]any{"ok": true})
}
