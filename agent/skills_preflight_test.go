package agent

import (
	"fmt"
	"strings"
	"testing"
)

func TestSkillPreflightRanksVisibleSkillsWithoutCopyingDescriptions(t *testing.T) {
	block := SkillPreflightBlock([]SkillCandidate{
		{Name: "unrelated-writing", Description: "write short fiction unrelated to network assessment"},
		{Name: "nuclei-scan", Description: "Nuclei template based vulnerability scanning"},
		{Name: "web-fingerprint", Description: "identify Web frameworks and middleware fingerprints"},
	}, "用 nuclei 模板扫描目标，并识别 Web 框架指纹")
	if !strings.Contains(block, "nuclei-scan") || !strings.Contains(block, "web-fingerprint") {
		t.Fatalf("relevant visible skills missing from preflight: %q", block)
	}
	if strings.Contains(block, "unrelated-writing") {
		t.Fatalf("unrelated skill was recommended: %q", block)
	}
	if strings.Contains(block, "template based vulnerability scanning") || !strings.Contains(block, "不扩大任务范围") {
		t.Fatalf("preflight must name skills without copying their text and keep scope authoritative: %q", block)
	}
}

func TestSkillPreflightIsSilentForNoMatchAndBoundsResults(t *testing.T) {
	if got := SkillPreflightBlock(nil, "scan"); got != "" {
		t.Fatalf("no visible skills should produce no block, got %q", got)
	}
	if got := SkillPreflightBlock([]SkillCandidate{{Name: "web-fingerprint", Description: "identify web frameworks"}}, "write a poem about clouds"); got != "" {
		t.Fatalf("unrelated query should produce no block, got %q", got)
	}
	var candidates []SkillCandidate
	for i := 0; i < 8; i++ {
		candidates = append(candidates, SkillCandidate{Name: fmt.Sprintf("nuclei-scan-%02d", i), Description: "nuclei scan templates"})
	}
	got := SkillPreflightBlock(candidates, "nuclei scan")
	if count := strings.Count(got, "\n- '"); count != skillPreflightLimit {
		t.Fatalf("preflight recommended %d skills, want %d: %q", count, skillPreflightLimit, got)
	}
}
