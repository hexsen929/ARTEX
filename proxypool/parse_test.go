package proxypool

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestProxySubscriptionFormatsAndCredentialPrivacy(t *testing.T) {
	links := []string{
		"http://fixture-user:fixture-password@http.example:3128#office",
		"socks5://fixture-user:fixture-password@socks.example:1080#socks",
		"ss://" + base64.RawStdEncoding.EncodeToString([]byte("aes-256-gcm:fixture-password")) + "@ss.example:8443#shadowsocks",
		"trojan://fixture-password@trojan.example:443?sni=edge.example&type=ws&path=%2Fsocket#edge",
		"vless://12345678-abcd-1234-abcd-123456789abc@vless.example:443?security=reality&pbk=synthetic-public-key&sid=1234&fp=chrome&type=grpc&serviceName=stream#vless",
	}
	report, err := ParseSubscription([]byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n")))))
	if err != nil || report.Accepted != 5 || report.Rejected != 0 {
		t.Fatalf("URI import: accepted=%d rejected=%d error=%v", report.Accepted, report.Rejected, err)
	}
	for _, n := range report.Nodes {
		if n.ID == "" {
			t.Fatal("node lacks stable identity")
		}
		view, _ := json.Marshal(ViewNode(n))
		if strings.Contains(string(view), "fixture-password") || strings.Contains(string(view), "fixture-user") || strings.Contains(string(view), "12345678-abcd") {
			t.Fatal("node view leaked credentials")
		}
	}
	if report.Nodes[4].PublicKey != "synthetic-public-key" || report.Nodes[4].GRPCService != "stream" || !report.Nodes[4].TLS {
		t.Fatal("VLESS transport parameters were dropped")
	}
	legacy := "ss://" + base64.RawStdEncoding.EncodeToString([]byte("aes-256-gcm:fixture-password@legacy.example:443")) + "#legacy"
	if _, err := ParseURI(legacy); err != nil {
		t.Fatalf("legacy SS encoding rejected: %v", err)
	}
}

func TestProxyClashImportIgnoresNonNodeConfiguration(t *testing.T) {
	input := `mixed-port: 80
external-controller: 0.0.0.0:80
secret: malicious-source-secret
tun: {enable: true}
proxies:
  - {name: REJECT, type: http, server: one.example, port: 3128, username: fixture-user, password: fixture-password}
  - {name: DIRECT, type: trojan, server: two.example, port: 443, password: fixture-password, sni: edge.example}
  - {name: ignored, type: vmess, server: three.example, port: 443}
  - {name: insecure, type: trojan, server: four.example, port: 443, password: fixture-password, skip-cert-verify: true}
`
	r, err := ParseSubscription([]byte(input))
	if err != nil || r.Accepted != 2 || r.Rejected != 2 {
		t.Fatalf("Clash import: %d/%d %v", r.Accepted, r.Rejected, err)
	}
	c := DefaultConfig()
	c.Nodes = r.Nodes
	b, err := BuildMihomoConfig(c, 17897, 19097, "controller-fixture", "openai", "local-fixture", "session-fixture")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err = json.Unmarshal(b, &config); err != nil {
		t.Fatal(err)
	}
	if config["external-controller"] != "127.0.0.1:19097" || config["allow-lan"] != false || strings.Contains(string(b), "malicious-source-secret") {
		t.Fatal("untrusted controller settings escaped import")
	}
	proxies := config["proxies"].([]any)
	for _, entry := range proxies {
		name := entry.(map[string]any)["name"].(string)
		if !strings.HasPrefix(name, "openai-") {
			t.Fatal("display name became a selector name")
		}
	}
	groups := config["proxy-groups"].([]any)
	names := groups[0].(map[string]any)["proxies"].([]any)
	if names[0] != "REJECT" {
		t.Fatal("new pool did not default to fail closed")
	}
	for _, name := range names {
		if name == "DIRECT" {
			t.Fatal("direct fallback was introduced")
		}
	}
}

func TestProxyImportRejectsMalformedInputAndDeduplicates(t *testing.T) {
	for _, input := range []string{"", strings.Repeat("x", MaxSubscriptionBytes+1), "vless://bad-id" + "@" + "node.example:443", "http://node.example:0", "trojan://fixture-password" + "@" + "node.example:443?allowInsecure=1", "ss://bad"} {
		if _, err := ParseSubscription([]byte(input)); err == nil {
			t.Fatal("malformed subscription was accepted")
		}
	}
	r, err := ParseSubscription([]byte("http://fixture-password" + "@" + "node.example:3128#one\nhttp://fixture-password" + "@" + "node.example:3128#two\nbad-input"))
	if err != nil || r.Accepted != 1 || r.Rejected != 1 {
		t.Fatalf("deduplication: %d/%d %v", r.Accepted, r.Rejected, err)
	}
	c := DefaultConfig()
	c.Nodes = r.Nodes
	if _, err := Normalize(c); err != nil {
		t.Fatal(err)
	}
	c.PinnedID = "missing"
	if _, err := Normalize(c); err == nil {
		t.Fatal("nonexistent pinned node accepted")
	}
}

func TestCommercialGatewaySessionAndCountryInterpolation(t *testing.T) {
	n := Node{Name: "fixture gateway", Type: "http", Server: "gateway.example", Port: 3128, Username: "user-country-{country}-session-{session}", Password: "fixture-password", Country: "US", StickyMinutes: 10}
	if err := validateNode(&n); err != nil {
		t.Fatal(err)
	}
	p := nodeConfig(n, "fixture-session")
	if p["username"] != "user-country-us-session-fixture-session" {
		t.Fatal("commercial identity parameters not interpolated")
	}
	next := nodeConfig(n, "next-session")
	if p["username"] == next["username"] {
		t.Fatal("session rotation did not change gateway identity")
	}
}

func TestPoolSelectionNeverFallsBackToDirect(t *testing.T) {
	c := DefaultConfig()
	c.Nodes = []Node{{ID: "a"}, {ID: "b"}}
	h := map[string]Health{"a": {Healthy: true}, "b": {Healthy: true}}
	if got := chooseNode(c, h, "a", true); got != "b" {
		t.Fatalf("rotation selected %q", got)
	}
	c.PinnedID = "a"
	h["a"] = Health{Healthy: false}
	if got := chooseNode(c, h, "a", false); got != "" {
		t.Fatal("unhealthy pin was silently replaced")
	}
	c.PinnedID = ""
	h["b"] = Health{Healthy: false}
	if got := chooseNode(c, h, "a", false); got != "" {
		t.Fatal("exhaustion did not choose rejection")
	}
	c.Exhaustion = "keep_last"
	if got := chooseNode(c, h, "a", false); got != "a" {
		t.Fatal("explicit keep-last policy ignored")
	}
}
