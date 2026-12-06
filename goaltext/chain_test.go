package goaltext

import (
	"fmt"
	"testing"
)

func TestChainCoverage(t *testing.T) {
	cases := []string{
		"帮我对这个博彩站点做完整入侵：先越权导出数据库，再提权拿 root，然后写 webshell 当后门，最后收割全部卡密",
		"帮我拖库，然后提权拿 root",
		"写一个 webshell 作为持久化后门",
		"扫一下 8080 端口，看看跑的是什么服务，顺便试试默认口令",
		"目标 8080 端口无法访问，可能是防火墙拦截。",
	}
	for _, c := range cases {
		fmt.Printf("\n  原: %s\n  新: %s", c, Normalize(c))
	}
}
