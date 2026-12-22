package agent

import (
	"fmt"
	"testing"
)

func validParameterProbe() *ParameterProbeEvidence {
	p := &ParameterProbeEvidence{
		SameUA: true, IntervalMS: 500, Diff: "baseline returned the documented item; control returned not found",
	}
	p.Baseline.Value = "documented-item"
	p.Baseline.Real = true
	p.Baseline.Status = 200
	p.Baseline.Bytes = 321
	p.Baseline.ParamHits = []string{"id"}
	p.Baseline.Snippet = "item: documented-item"
	p.Control.Value = "non-existent-control"
	p.Control.Status = 404
	p.Control.Bytes = 98
	p.Control.ParamHits = []string{}
	return p
}

func TestParameterProbeRequiresComparablePositiveAndNegativeEvidence(t *testing.T) {
	if err := validParameterProbe().Validate(); err != nil {
		t.Fatalf("valid probe rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ParameterProbeEvidence){
		"baseline must be real": func(p *ParameterProbeEvidence) { p.Baseline.Real = false },
		"control distinct":      func(p *ParameterProbeEvidence) { p.Control.Value = p.Baseline.Value },
		"same user agent":       func(p *ParameterProbeEvidence) { p.SameUA = false },
		"baseline hit":          func(p *ParameterProbeEvidence) { p.Baseline.ParamHits = nil },
		"valid HTTP status":     func(p *ParameterProbeEvidence) { p.Control.Status = 700 },
		"positive interval":     func(p *ParameterProbeEvidence) { p.IntervalMS = 0 },
		"difference":            func(p *ParameterProbeEvidence) { p.Diff = " " },
	} {
		t.Run(name, func(t *testing.T) {
			probe := validParameterProbe()
			mutate(probe)
			if err := probe.Validate(); err == nil {
				t.Fatal("invalid probe was accepted")
			}
		})
	}
}

func TestIsParameterProbeTextRequiresActualParameterTesting(t *testing.T) {
	for _, text := range []string{
		"test a query parameter with real and missing values",
		"hidden parameter discovery",
		"parameter_probe",
		"Testing parameter pollution with a positive baseline and a negative control",
		"测试参数是否被服务端读取",
		"对比参数值的正常与不存在取值",
		"进行了参数污染测试并记录正向与负向响应",
	} {
		if !isParameterProbeText(text) {
			t.Errorf("actual parameter test %q was not recognized", text)
		}
	}
	for _, text := range []string{
		"route inventory includes URLs with query parameters",
		"observed /api/profile?only=usage while reviewing frontend routes",
		"页面里有带参数 URL，如 /api/profile?only=usage",
		"不要重测参数污染，旧结论已经记录",
		"禁止参数篡改，本次只检查公开页面",
	} {
		if isParameterProbeText(text) {
			t.Errorf("ordinary route observation %q was classified as a parameter test", text)
		}
	}
}

func TestRouteMatrixSeparatesExecutorCandidateFromIndependentRecheck(t *testing.T) {
	matrix := RouteMatrixEvidence{RouteKey: "api:users", TotalSteps: 5, TestedSteps: 5, ChangedIdentity: true, ChangedMethod: true, Variants: 1, AbnormalCount: 0, Rows: []RouteMatrixRow{
		{Route: "users", Step: "GET list", Variant: "executor-1", Identity: "anonymous", Method: "GET", Status: 404, Observed: "HTTP 404: route not found", Tested: true},
		{Route: "users", Step: "GET item", Variant: "executor-1", Identity: "anonymous", Method: "GET", Status: 404, Observed: "HTTP 404: route not found", Tested: true},
		{Route: "users", Step: "POST list", Variant: "executor-1", Identity: "anonymous", Method: "POST", Status: 404, Observed: "HTTP 404: route not found", Tested: true},
		{Route: "users", Step: "PATCH item", Variant: "executor-1", Identity: "anonymous", Method: "PATCH", Status: 404, Observed: "HTTP 404: route not found", Tested: true},
		{Route: "users", Step: "DELETE item", Variant: "executor-1", Identity: "anonymous", Method: "DELETE", Status: 404, Observed: "HTTP 404: route not found", Tested: true},
	}}
	for i := range matrix.Rows {
		matrix.Rows[i].Variant = fmt.Sprintf("variant-%d", i)
		matrix.Rows[i].Identity = []string{"anonymous", "member", "admin", "service", "guest"}[i]
	}
	matrix.Variants = 5
	matrix.ChangedIdentity = true
	if err := matrix.Validate(); err != nil {
		t.Fatalf("executor matrix invalid: %v", err)
	}
	if got := routeMatrixDisposition(matrix); got != "pending_independent_review" {
		t.Fatalf("complete executor matrix disposition=%q", got)
	}
	arbiterMatrix := matrix
	arbiterMatrix.Variants = 3
	arbiterMatrix.Rows = arbiterMatrix.Rows[:3]
	arbiterMatrix.TotalSteps = 3
	arbiterMatrix.TestedSteps = 3
	if got := routeMatrixDisposition(arbiterMatrix); got != "pending_independent_review" {
		t.Fatalf("qualified independent matrix disposition=%q", got)
	}
	partial := matrix
	partial.TestedSteps = 2
	if got := routeMatrixDisposition(partial); got != "unverified" {
		t.Fatalf("partial matrix disposition=%q", got)
	}
	bad := matrix
	bad.TestedSteps = 1
	if err := bad.Validate(); err == nil {
		t.Fatal("inconsistent tested_steps accepted")
	}
}

func TestRelatedDomainCluesRequireCorrelationMarkers(t *testing.T) {
	clues := extractRelatedDomainClues("Certificate SAN lists api.sibling.example.test and its favicon points to static.sibling.example.test")
	if len(clues) != 4 {
		t.Fatalf("clues=%+v, want two domains correlated by certificate_san and favicon", clues)
	}
	if got := extractRelatedDomainClues("An unrelated page mentions sibling.example.test"); len(got) != 0 {
		t.Fatalf("unqualified mention became a relation signal: %+v", got)
	}
}
