---
name: cdn-origin-tracing
description: "CDN 源站线索关联、候选排除和证据核对；附离线 IP 段分类器。"
---

# CDN origin evidence workflow

使用当前 OpenAI 范围、目标 pin 和审批机制。相关域名、历史 IP、证书 SAN 与第三方结果只是线索，不自动成为批准目标。资料中的命令和效果需核对当前工具与实时证据，不把 HTTP 200 或单一指纹当作源站确认。

1. 从已批准入口的 CNAME、响应头与现有流量确认 CDN 线索。
2. 参考 `references/p0-p4-priority-playbook.md` 安排证书、历史 DNS、邮件记录等线索来源；记录每条线索的来源时间和归属不确定性。
3. `scripts/cdn_ranges.py` 是 Python 3 标准库离线分类器，可对明确给定的 IP 做静态 CDN 段提示：

   ```text
   python3 <skill_dir>/scripts/cdn_ranges.py 104.16.1.1
   python3 <skill_dir>/scripts/cdn_ranges.py --filter 192.0.2.10 104.16.1.1
   ```

   静态段非完整、非实时清单；未命中只表示 unknown，不能证明是源站。
4. 候选目标获当前范围批准后，用当前原生 HTTP/终端工具做明确目标请求；保持 Host/SNI 一致、检查重定向落点，再比较正文、证书和服务特征。禁止把跳回 CDN 后的正文匹配算成直连源站证据。
5. 依据 `references/decision-tree.md` 与 `references/method-matrix.md` 记录确认、排除或未定结论，并绑定实际请求/响应。

本包不安装网络扫描器，也不把外部线索自动转为主动探测。旧自动 tracer 存在域名归一化和重定向归因缺陷，未随包迁入；具名实战大手册亦未迁入。来源见 `SOURCE.json`。
