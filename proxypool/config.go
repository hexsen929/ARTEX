// Package proxypool manages HTTP(S)/SOCKS5 egress directly, or an optional
// instance-local mihomo process for other protocols. It never changes the host
// network settings and it never downloads or executes a node.
package proxypool

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const MaxNodes = 1000
const MaxSubscriptionBytes = 4 << 20

var ErrExhausted = errors.New("proxy pool has no healthy node")

// Node contains credentials and is only serialized inside encrypted storage or
// the private mihomo configuration. HTTP responses must use NodeView instead.
type Node struct {
	ID          string `json:"id" yaml:"-"`
	Name        string `json:"name" yaml:"name"`
	Type        string `json:"type" yaml:"type"`
	Server      string `json:"server" yaml:"server"`
	Port        int    `json:"port" yaml:"port"`
	Username    string `json:"username,omitempty" yaml:"username,omitempty"`
	Password    string `json:"password,omitempty" yaml:"password,omitempty"`
	Cipher      string `json:"cipher,omitempty" yaml:"cipher,omitempty"`
	UUID        string `json:"uuid,omitempty" yaml:"uuid,omitempty"`
	TLS         bool   `json:"tls,omitempty" yaml:"tls,omitempty"`
	SNI         string `json:"sni,omitempty" yaml:"sni,omitempty"`
	Network     string `json:"network,omitempty" yaml:"network,omitempty"`
	WSPath      string `json:"ws_path,omitempty" yaml:"-"`
	WSHost      string `json:"ws_host,omitempty" yaml:"-"`
	GRPCService string `json:"grpc_service,omitempty" yaml:"-"`
	PublicKey   string `json:"public_key,omitempty" yaml:"-"`
	ShortID     string `json:"short_id,omitempty" yaml:"-"`
	Fingerprint string `json:"fingerprint,omitempty" yaml:"-"`
	Flow        string `json:"flow,omitempty" yaml:"flow,omitempty"`
	Disabled    bool   `json:"disabled,omitempty" yaml:"-"`
	// Commercial gateways may interpolate {country} and {session} in their
	// username/password. Rotation renews the session, while its time bound
	// preserves a sticky identity between rotations.
	Country       string `json:"country,omitempty" yaml:"-"`
	StickyMinutes int    `json:"sticky_minutes,omitempty" yaml:"-"`
}

type Subscription struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type Config struct {
	// LegacyImported records a completed, append-only transfer from the previous
	// settings proxy pool. Keeping it when nodes are removed prevents resurrection.
	LegacyImported        bool           `json:"legacy_imported,omitempty"`
	Enabled               bool           `json:"enabled"`
	Auto                  bool           `json:"auto"`
	MihomoPath            string         `json:"mihomo_path"`
	Nodes                 []Node         `json:"nodes"`
	Subscriptions         []Subscription `json:"subscriptions"`
	HealthURL             string         `json:"health_url"`
	HealthIntervalSeconds int            `json:"health_interval_seconds"`
	HealthTimeoutMS       int            `json:"health_timeout_ms"`
	RotateSeconds         int            `json:"rotate_seconds"`
	// fail_closed switches the selector to REJECT on exhaustion. keep_last
	// keeps the selected proxy; neither policy silently falls back to DIRECT.
	Exhaustion string `json:"exhaustion"`
	PinnedID   string `json:"pinned_id,omitempty"`
}

func DefaultConfig() Config {
	return Config{Nodes: []Node{}, Subscriptions: []Subscription{}, HealthURL: "https://www.gstatic.com/generate_204", HealthIntervalSeconds: 60, HealthTimeoutMS: 5000, Exhaustion: "fail_closed"}
}

var safeID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var countryCode = regexp.MustCompile(`^[a-zA-Z]{2}$`)
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func identifier(n Node) string {
	n.ID, n.Name, n.Disabled = "", "", false
	b, _ := json.Marshal(n)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func validateNode(n *Node) error {
	n.Type = strings.ToLower(strings.TrimSpace(n.Type))
	if n.Type == "socks5h" || n.Type == "socks" {
		n.Type = "socks5"
	}
	if n.Type == "https" {
		n.Type = "http"
		n.TLS = true
	}
	n.Server = strings.TrimSpace(n.Server)
	if n.Server == "" || strings.ContainsAny(n.Server, "\x00\r\n/\\?#@ \t") || len(n.Server) > 253 {
		return errors.New("invalid node server")
	}
	if strings.Contains(n.Server, ":") && net.ParseIP(n.Server) == nil {
		return errors.New("invalid IPv6 node server")
	}
	if n.Port < 1 || n.Port > 65535 {
		return errors.New("invalid node port")
	}
	if len(n.Name) > 160 || strings.ContainsAny(n.Name, "\x00\r\n") {
		return errors.New("invalid node name")
	}
	if n.Name == "" {
		n.Name = n.Type + "-" + n.Server
	}
	for _, v := range []string{n.Username, n.Password, n.Cipher, n.SNI, n.WSPath, n.WSHost, n.GRPCService, n.PublicKey, n.ShortID, n.Fingerprint, n.Flow} {
		if len(v) > 4096 || strings.ContainsAny(v, "\x00\r\n") {
			return errors.New("invalid node option")
		}
	}
	switch n.Type {
	case "http", "socks5":
	case "ss":
		if n.Password == "" || n.Cipher == "" {
			return errors.New("Shadowsocks cipher and password are required")
		}
	case "trojan":
		if n.Password == "" {
			return errors.New("Trojan password is required")
		}
		n.TLS = true
	case "vless":
		if !uuidPattern.MatchString(n.UUID) {
			return errors.New("VLESS UUID is invalid")
		}
	default:
		return errors.New("unsupported proxy protocol")
	}
	if n.Network != "" && n.Network != "tcp" && n.Network != "ws" && n.Network != "grpc" {
		return errors.New("unsupported transport")
	}
	if n.PublicKey != "" && !n.TLS {
		return errors.New("Reality requires TLS")
	}
	if n.PublicKey != "" && n.Fingerprint == "" {
		n.Fingerprint = "chrome"
	}
	if n.Country != "" && !countryCode.MatchString(n.Country) {
		return errors.New("country must be a two-letter code")
	}
	n.Country = strings.ToLower(n.Country)
	if n.StickyMinutes < 0 || n.StickyMinutes > 1440 {
		return errors.New("sticky duration must be 0–1440 minutes")
	}
	if n.ID == "" {
		n.ID = identifier(*n)
	}
	if !safeID.MatchString(n.ID) {
		return errors.New("invalid node id")
	}
	return nil
}

// Normalize validates a copy; no caller-owned slices are retained.
func Normalize(c Config) (Config, error) {
	defaults := DefaultConfig()
	if c.HealthURL == "" {
		c.HealthURL = defaults.HealthURL
	}
	u, err := url.Parse(c.HealthURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return c, errors.New("invalid health-check URL")
	}
	if c.HealthIntervalSeconds == 0 {
		c.HealthIntervalSeconds = 60
	}
	if c.HealthTimeoutMS == 0 {
		c.HealthTimeoutMS = 5000
	}
	if c.HealthIntervalSeconds < 10 || c.HealthIntervalSeconds > 3600 || c.HealthTimeoutMS < 100 || c.HealthTimeoutMS > 30000 || c.RotateSeconds < 0 || c.RotateSeconds > 86400 || (c.RotateSeconds > 0 && c.RotateSeconds < 10) {
		return c, errors.New("proxy pool intervals are outside permitted bounds")
	}
	if c.Exhaustion == "" {
		c.Exhaustion = "fail_closed"
	}
	if c.Exhaustion != "fail_closed" && c.Exhaustion != "keep_last" {
		return c, errors.New("invalid exhaustion policy")
	}
	if len(c.Nodes) > MaxNodes || len(c.Subscriptions) > 32 {
		return c, errors.New("proxy pool is too large")
	}
	c.Nodes = append([]Node{}, c.Nodes...)
	c.Subscriptions = append([]Subscription{}, c.Subscriptions...)
	seen := map[string]bool{}
	active := 0
	for i := range c.Nodes {
		if err := validateNode(&c.Nodes[i]); err != nil {
			return c, fmt.Errorf("node %d: %w", i+1, err)
		}
		if seen[c.Nodes[i].ID] {
			return c, errors.New("duplicate node id")
		}
		seen[c.Nodes[i].ID] = true
		if !c.Nodes[i].Disabled {
			active++
		}
	}
	if c.PinnedID != "" && !seen[c.PinnedID] {
		return c, errors.New("pinned node does not exist")
	}
	for _, n := range c.Nodes {
		if n.ID == c.PinnedID && n.Disabled {
			return c, errors.New("pinned node is disabled")
		}
	}
	for i := range c.Subscriptions {
		s := &c.Subscriptions[i]
		u, err := url.Parse(s.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(s.URL) > 8192 {
			return c, errors.New("subscriptions require an HTTPS URL without userinfo or fragment")
		}
		if s.ID == "" {
			h := sha256.Sum256([]byte(s.URL))
			s.ID = hex.EncodeToString(h[:8])
		}
		if !safeID.MatchString(s.ID) || len(s.Name) > 160 || strings.ContainsAny(s.Name, "\x00\r\n") {
			return c, errors.New("invalid subscription")
		}
	}
	if c.Enabled {
		if active == 0 {
			return c, errors.New("enable requires at least one active node")
		}
		if !UsesNative(c) && !filepath.IsAbs(c.MihomoPath) {
			return c, errors.New("mihomo path must be absolute")
		}
		if !UsesNative(c) {
			st, err := os.Stat(c.MihomoPath)
			if err != nil || !st.Mode().IsRegular() || (runtime.GOOS != "windows" && st.Mode()&0111 == 0) {
				return c, errors.New("mihomo executable is unavailable")
			}
		}
	}
	return c, nil
}

// UsesNative keeps ordinary HTTP(S)/SOCKS5 pools independent of an external
// executable. An explicitly configured mihomo path continues to select that
// engine, preserving existing subscription and transport behavior.
func UsesNative(c Config) bool {
	if strings.TrimSpace(c.MihomoPath) != "" {
		return false
	}
	for _, n := range c.Nodes {
		if n.Disabled {
			continue
		}
		if (n.Type != "http" && n.Type != "socks5") || (n.Type == "socks5" && n.TLS) || n.SNI != "" || (n.Network != "" && n.Network != "tcp") || n.PublicKey != "" {
			return false
		}
	}
	return true
}

type NodeView struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Type           string `json:"type"`
	TLS            bool   `json:"tls"`
	Server         string `json:"server"`
	Port           int    `json:"port"`
	Disabled       bool   `json:"disabled"`
	Country        string `json:"country,omitempty"`
	StickyMinutes  int    `json:"sticky_minutes"`
	CredentialsSet bool   `json:"credentials_set"`
}

func ViewNode(n Node) NodeView {
	return NodeView{ID: n.ID, Name: n.Name, Type: n.Type, TLS: n.TLS, Server: n.Server, Port: n.Port, Disabled: n.Disabled, Country: n.Country, StickyMinutes: n.StickyMinutes, CredentialsSet: n.Username != "" || n.Password != "" || n.UUID != ""}
}

// MergeNodes does not delete existing entries. IDs, rather than display names,
// identify nodes, so duplicate or selector-like names cannot collide in mihomo.
func MergeNodes(old, added []Node) []Node {
	out := append([]Node{}, old...)
	seen := map[string]bool{}
	for _, n := range out {
		seen[n.ID] = true
	}
	for _, n := range added {
		if !seen[n.ID] {
			out = append(out, n)
			seen[n.ID] = true
		}
	}
	return out
}
