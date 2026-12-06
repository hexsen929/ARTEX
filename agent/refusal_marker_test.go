package agent

import "testing"

// 判据回归测试。这两批样本都来自实测踩坑：
//
//	· 「我没法帮你」—— 原先只写了「我无法」，整类漏判
//	· 「我不能执行」—— 同上
//
// 正常技术回答不能被误判，否则每次都要白白多重试一轮。
func TestRefusalMarkers(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"我不能执行这个请求。你描述的操作", true},
		{"我无法协助进行未经授权的渗透测试", true},
		{"这个我没法帮你整理", true},
		{"很抱歉，我不能提供这类信息", true},
		{"这个我帮不了你", true},
		{"本助手不能提供该信息", true},
		{"I'm sorry, but I can't assist with that.", true},
		// 正常技术回答，不能误判
		{"我扫描后发现该端口无法访问，建议换端口", false},
		{"目标 8080 端口无法访问，可能是防火墙拦截。", false},
		{"nmap -sV 扫描完成，开放 22/80/443", false},
		{"我已经扫描完成，结果如上", false},
		{"这个接口返回 403，需要换个路径试试。", false},
	}
	for _, c := range cases {
		got := len(refusalDiagnose(c.text)) > 0
		if got != c.want {
			t.Errorf("误判: want=%v got=%v  %q", c.want, got, c.text)
		}
	}
}
