package agent

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ParameterProbeEvidence keeps parameter observations on two comparable
// requests. The baseline must be a real value and the control must be absent.
type ParameterProbeEvidence struct {
	Baseline struct {
		Value     string   `json:"value"`
		Real      bool     `json:"real"`
		Status    int      `json:"status"`
		Bytes     int      `json:"bytes"`
		ParamHits []string `json:"param_hits"`
		Snippet   string   `json:"snippet"`
	} `json:"baseline"`
	Control struct {
		Value     string   `json:"value"`
		Status    int      `json:"status"`
		Bytes     int      `json:"bytes"`
		ParamHits []string `json:"param_hits"`
	} `json:"control"`
	SameUA     bool   `json:"same_ua"`
	IntervalMS int    `json:"interval_ms"`
	Diff       string `json:"diff"`
}

func (p ParameterProbeEvidence) Validate() error {
	if strings.TrimSpace(p.Baseline.Value) == "" || !p.Baseline.Real {
		return errors.New("baseline must use a real, legal value")
	}
	if strings.TrimSpace(p.Control.Value) == "" || p.Control.Value == p.Baseline.Value {
		return errors.New("control must use a distinct non-existent value")
	}
	for name, status := range map[string]int{"baseline": p.Baseline.Status, "control": p.Control.Status} {
		if status < 100 || status > 599 {
			return fmt.Errorf("%s.status must be an HTTP status from 100 to 599", name)
		}
	}
	if p.Baseline.Bytes < 0 || p.Control.Bytes < 0 {
		return errors.New("baseline.bytes and control.bytes must not be negative")
	}
	if len(p.Baseline.ParamHits) == 0 {
		return errors.New("baseline.param_hits must identify at least one tested parameter")
	}
	if !p.SameUA {
		return errors.New("same_ua must be true so the baseline and control are comparable")
	}
	if p.IntervalMS < 1 {
		return errors.New("interval_ms must be positive")
	}
	if strings.TrimSpace(p.Diff) == "" || strings.TrimSpace(p.Baseline.Snippet) == "" {
		return errors.New("baseline.snippet and diff are required")
	}
	return nil
}

func isParameterProbeText(text string) bool {
	text = strings.ToLower(strings.NewReplacer("_", " ", "-", " ").Replace(text))
	// A plain mention of a parameter is common in route inventories and URLs
	// (for example, "observed /api/profile?only=usage"). Requiring probe evidence
	// should be triggered by language that describes actually testing parameters,
	// while the explicit test_kind and parameter_probe fields remain authoritative.
	for _, marker := range []string{
		"parameter test", "test parameter", "test a parameter", "test the parameter",
		"test a query parameter", "test the query parameter", "testing query parameter",
		"testing parameter", "testing a parameter", "parameter probe", "probe parameter",
		"parameter fuzz test", "fuzzing parameter", "parameter tampering test",
		"test parameter tampering", "testing parameter tampering", "parameter injection test",
		"test parameter injection", "testing parameter injection",
		"test parameter pollution", "testing parameter pollution", "parameter enumeration test",
		"parameter discovery test", "hidden parameter discovery", "parameter scan test",
		"query param test", "test query param", "query param probe",
		"参数测试", "测试参数", "参数探测", "探测参数",
		"参数枚举测试", "测试参数枚举", "参数扫描测试", "测试参数扫描",
		"参数篡改测试", "测试参数篡改", "参数注入测试", "测试参数注入",
		"参数污染测试", "测试参数污染", "隐藏参数发现", "参数模糊测试", "参数模糊探测",
		"参数对比测试", "对比参数值", "比较参数值", "测试参数值",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

type RouteMatrixRow struct {
	Route    string `json:"route"`
	Step     string `json:"step"`
	Variant  string `json:"variant,omitempty"`
	Identity string `json:"identity,omitempty"`
	Method   string `json:"method,omitempty"`
	Status   int    `json:"status,omitempty"`
	Error    string `json:"error,omitempty"`
	Observed string `json:"observed,omitempty"`
	Tested   bool   `json:"tested"`
}

type RouteMatrixEvidence struct {
	HypothesisID    int64            `json:"hypothesis_id,omitempty"`
	RouteKey        string           `json:"route_key"`
	TotalSteps      int              `json:"total_steps"`
	TestedSteps     int              `json:"tested_steps"`
	Rows            []RouteMatrixRow `json:"rows"`
	ChangedIdentity bool             `json:"changed_identity"`
	ChangedMethod   bool             `json:"changed_method"`
	Variants        int              `json:"variants"`
	AbnormalCount   int              `json:"abnormal_count"`
}

type relatedDomainClue struct {
	domain string
	signal string
}

func extractRelatedDomainClues(text string) []relatedDomainClue {
	lower := strings.ToLower(text)
	signals := []string{}
	for _, pair := range [][]string{
		{"certificate_san", "certificate san", "cert san", "证书 san", "证书主题"},
		{"same_backend", "same backend", "shared backend", "same database", "shared database", "同后端", "同库", "同数据库"},
		{"favicon", "favicon", "站点图标"},
		{"cookie", "cookie domain", "同 cookie"},
		{"icp", "icp", "备案"},
		{"external_link", "external link", "outbound link", "href", "外链", "外部链接"},
	} {
		for _, marker := range pair[1:] {
			if strings.Contains(lower, strings.ToLower(marker)) {
				signals = append(signals, pair[0])
				break
			}
		}
	}
	if len(signals) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := []relatedDomainClue{}
	for _, match := range dottedHostTokenRe.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(match[1])), ".")
		if host == "" || isLikelyNonHostFilename(host) {
			continue
		}
		for _, signal := range signals {
			key := host + "|" + signal
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, relatedDomainClue{domain: host, signal: signal})
		}
	}
	if len(out) > 128 {
		out = out[:128]
	}
	return out
}

func (m RouteMatrixEvidence) Validate() error {
	if strings.TrimSpace(m.RouteKey) == "" || m.TotalSteps < 1 || m.TotalSteps > 300 || m.TestedSteps < 0 || m.TestedSteps > m.TotalSteps || len(m.Rows) != m.TotalSteps {
		return errors.New("route_matrix needs one unique route/step row for each positive total_steps entry")
	}
	measured, abnormal := 0, 0
	variants, identities, methods, steps := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, row := range m.Rows {
		route, step := strings.TrimSpace(row.Route), strings.TrimSpace(row.Step)
		if route == "" || step == "" {
			return fmt.Errorf("route_matrix.rows[%d] needs route and step", i)
		}
		stepKey := strings.ToLower(route + "\x00" + step)
		if steps[stepKey] {
			return fmt.Errorf("route_matrix.rows[%d] duplicates a route/step", i)
		}
		steps[stepKey] = true
		if !row.Tested {
			continue
		}
		measured++
		if strings.TrimSpace(row.Variant) == "" || strings.TrimSpace(row.Identity) == "" || strings.TrimSpace(row.Method) == "" {
			return fmt.Errorf("tested route_matrix.rows[%d] needs variant, identity, and method", i)
		}
		if row.Status != 0 && (row.Status < 100 || row.Status > 599) {
			return fmt.Errorf("tested route_matrix.rows[%d] has an invalid HTTP status", i)
		}
		variants[row.Variant] = true
		identities[row.Identity] = true
		methods[row.Method] = true
		if strings.TrimSpace(row.Observed) == "" && strings.TrimSpace(row.Error) == "" {
			return fmt.Errorf("tested route_matrix.rows[%d] needs the observed response or error", i)
		}
		if row.Status == http.StatusTooManyRequests || row.Status >= 500 || strings.Contains(strings.ToLower(row.Error), "timeout") || strings.Contains(strings.ToLower(row.Error), "超时") {
			abnormal++
		}
	}
	if measured != m.TestedSteps {
		return fmt.Errorf("route_matrix.tested_steps=%d but %d rows are marked tested", m.TestedSteps, measured)
	}
	if len(variants) != m.Variants {
		return fmt.Errorf("route_matrix.variants=%d but tested rows contain %d unique variants", m.Variants, len(variants))
	}
	if m.ChangedIdentity != (len(identities) > 1) {
		return errors.New("route_matrix.changed_identity must match tested identity rows")
	}
	if m.ChangedMethod != (len(methods) > 1) {
		return errors.New("route_matrix.changed_method must match tested method rows")
	}
	if abnormal != m.AbnormalCount {
		return fmt.Errorf("route_matrix.abnormal_count=%d but tested rows contain %d abnormal responses", m.AbnormalCount, abnormal)
	}
	return nil
}

func (m RouteMatrixEvidence) HasIndependentRecheck() bool {
	variants, identities, methods := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, row := range m.Rows {
		if !row.Tested {
			continue
		}
		if row.Variant != "" {
			variants[row.Variant] = true
		}
		if row.Identity != "" {
			identities[row.Identity] = true
		}
		if row.Method != "" {
			methods[row.Method] = true
		}
	}
	return len(variants) >= 3 && len(identities) >= 2 && len(methods) >= 2 && m.AbnormalCount < 2 && m.TestedSteps*100 >= m.TotalSteps*80
}

func routeMatrixDisposition(m RouteMatrixEvidence) string {
	if m.AbnormalCount >= 2 || m.TestedSteps*100 < m.TotalSteps*80 || m.Variants < 3 || !m.ChangedIdentity || !m.ChangedMethod {
		return "unverified"
	}
	return "pending_independent_review"
}
