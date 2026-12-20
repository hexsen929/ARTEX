package agent

import "testing"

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
