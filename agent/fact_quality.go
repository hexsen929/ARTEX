package agent

import (
	"errors"
	"fmt"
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
	text = strings.ToLower(text)
	return strings.Contains(text, "parameter") || strings.Contains(text, "query param") || strings.Contains(text, "参数")
}
