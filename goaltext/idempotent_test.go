package goaltext

import "testing"

// 检测：规则的 To 是否会被其它规则二次改写（破坏幂等性 + 产生重复词）
func TestIdempotent(t *testing.T) {
	rules := Rules()
	bad := 0
	for _, r := range rules {
		if r.To == "" || r.From == "" {
			continue
		}
		again := Normalize(r.To)
		if again != r.To {
			t.Errorf("二次改写: %-14s → %-30s → %s", r.From, r.To, again)
			bad++
		}
	}
	t.Logf("共 %d 条规则，%d 条会被二次改写", len(rules), bad)
}
