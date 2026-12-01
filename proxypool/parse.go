package proxypool

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

func decode64(raw string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.RawStdEncoding, base64.StdEncoding, base64.RawURLEncoding, base64.URLEncoding} {
		if b, err := enc.DecodeString(raw); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid subscription encoding")
}

func ParseURI(raw string) (Node, error) {
	n := Node{}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return n, errors.New("invalid proxy URI")
	}
	n.Type = strings.ToLower(u.Scheme)
	n.Name = u.Fragment
	if n.Type == "ss" {
		// SIP002 allows base64(method:password) userinfo, or a base64-encoded
		// legacy method:password@host:port payload.
		payload := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(raw), "ss://"), "#", 2)[0]
		payload = strings.SplitN(payload, "?", 2)[0]
		if !strings.Contains(payload, "@") {
			b, e := decode64(payload)
			if e != nil {
				return n, e
			}
			payload = string(b)
		}
		at := strings.LastIndex(payload, "@")
		if at < 1 {
			return n, errors.New("invalid Shadowsocks URI")
		}
		userinfo := payload[:at]
		if !strings.Contains(userinfo, ":") {
			b, e := decode64(userinfo)
			if e != nil {
				return n, e
			}
			userinfo = string(b)
		}
		pair := strings.SplitN(userinfo, ":", 2)
		if len(pair) != 2 {
			return n, errors.New("invalid Shadowsocks credentials")
		}
		n.Cipher, _ = url.PathUnescape(pair[0])
		n.Password, _ = url.PathUnescape(pair[1])
		h, p, e := net.SplitHostPort(strings.TrimSuffix(payload[at+1:], "/"))
		if e != nil {
			return n, errors.New("invalid proxy address")
		}
		n.Server = h
		n.Port, _ = strconv.Atoi(p)
		if u.Query().Get("plugin") != "" {
			return n, errors.New("Shadowsocks plugins are not supported")
		}
	} else {
		n.Server = u.Hostname()
		n.Port, _ = strconv.Atoi(u.Port())
		if u.User != nil {
			n.Username = u.User.Username()
			n.Password, _ = u.User.Password()
		}
		q := u.Query()
		switch n.Type {
		case "http", "https", "socks5", "socks5h", "socks":
		case "trojan":
			n.Password = n.Username
			n.Username = ""
			n.TLS = true
		case "vless":
			n.UUID = n.Username
			n.Username = ""
			n.TLS = q.Get("security") == "tls" || q.Get("security") == "reality"
		default:
			return n, errors.New("unsupported proxy URI scheme")
		}
		n.Network = q.Get("type")
		n.SNI = q.Get("sni")
		n.WSPath = q.Get("path")
		n.WSHost = q.Get("host")
		n.GRPCService = q.Get("serviceName")
		n.PublicKey = q.Get("pbk")
		n.ShortID = q.Get("sid")
		n.Fingerprint = q.Get("fp")
		n.Flow = q.Get("flow")
		if n.SNI == "" {
			n.SNI = q.Get("peer")
		}
		if q.Get("allowInsecure") == "1" || q.Get("insecure") == "1" {
			return n, errors.New("insecure TLS proxy links are not accepted")
		}
	}
	if err := validateNode(&n); err != nil {
		return Node{}, err
	}
	return n, nil
}

type ImportReport struct {
	Nodes    []Node `json:"-"`
	Accepted int    `json:"accepted"`
	Rejected int    `json:"rejected"`
}

type clashNode struct {
	Node              `yaml:",inline"`
	SkipCertVerify    bool   `yaml:"skip-cert-verify"`
	Servername        string `yaml:"servername"`
	ClientFingerprint string `yaml:"client-fingerprint"`
	WSOpts            struct {
		Path    string            `yaml:"path"`
		Headers map[string]string `yaml:"headers"`
	} `yaml:"ws-opts"`
	GRPCOpts struct {
		Service string `yaml:"grpc-service-name"`
	} `yaml:"grpc-opts"`
	RealityOpts struct {
		PublicKey string `yaml:"public-key"`
		ShortID   string `yaml:"short-id"`
	} `yaml:"reality-opts"`
}

// ParseSubscription reads Clash YAML/JSON or plain/base64 URI lists. Only the
// explicitly modeled node fields are used: providers, rules, tun, listeners,
// external-controller and arbitrary keys from a subscription are never applied.
func ParseSubscription(data []byte) (ImportReport, error) {
	r := ImportReport{Nodes: []Node{}}
	if len(data) == 0 || len(data) > MaxSubscriptionBytes {
		return r, errors.New("subscription must contain 1–4194304 bytes")
	}
	raw := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	var doc struct {
		Proxies []clashNode `yaml:"proxies"`
	}
	if yaml.Unmarshal([]byte(raw), &doc) == nil && len(doc.Proxies) > 0 {
		if len(doc.Proxies) > MaxNodes {
			return r, errors.New("too many subscription nodes")
		}
		for _, item := range doc.Proxies {
			n := item.Node
			n.SNI = item.Servername
			n.Fingerprint = item.ClientFingerprint
			if n.SNI == "" {
				n.SNI = item.Node.SNI
			}
			n.WSPath = item.WSOpts.Path
			n.WSHost = item.WSOpts.Headers["Host"]
			n.GRPCService = item.GRPCOpts.Service
			n.PublicKey = item.RealityOpts.PublicKey
			n.ShortID = item.RealityOpts.ShortID
			if item.SkipCertVerify || validateNode(&n) != nil {
				r.Rejected++
				continue
			}
			r.Nodes = append(r.Nodes, n)
		}
	} else {
		if !strings.Contains(raw, "://") {
			b, err := decode64(strings.Join(strings.Fields(raw), ""))
			if err != nil {
				return r, err
			}
			raw = string(b)
		}
		lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
		if len(lines) > MaxNodes*2 {
			return r, errors.New("too many subscription lines")
		}
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			n, err := ParseURI(line)
			if err != nil {
				r.Rejected++
				continue
			}
			r.Nodes = append(r.Nodes, n)
			if len(r.Nodes) > MaxNodes {
				return r, errors.New("too many subscription nodes")
			}
		}
	}
	r.Nodes = MergeNodes(nil, r.Nodes)
	r.Accepted = len(r.Nodes)
	if r.Accepted == 0 {
		return r, errors.New("subscription contains no supported valid nodes")
	}
	return r, nil
}
