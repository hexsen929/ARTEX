package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/Autumn-27/artex/proxypool"
)

type legacyProxyEntry struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	RawURL           string `json:"raw_url"`
	Enabled          bool   `json:"enabled"`
	ProtocolAuto     bool   `json:"protocol_auto"`
	DetectedProtocol string `json:"detected_protocol"`
}

// ImportLegacyProxyPool copies the old stored list once. Existing egress
// settings are authoritative and the legacy settings row remains intact.
func (d *DB) ImportLegacyProxyPool(ctx context.Context) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("cannot open legacy import transaction")
	}
	defer tx.Rollback()

	var current string
	c := proxypool.DefaultConfig()
	err = tx.QueryRowContext(ctx, `SELECT config::text FROM proxy_pool_config WHERE id=1 FOR UPDATE`).Scan(&current)
	hasConfig := err == nil
	switch {
	case hasConfig:
		c, err = decodeProxyPoolConfig(current)
		if err != nil {
			return errors.New("cannot read current proxy configuration")
		}
	case !errors.Is(err, sql.ErrNoRows):
		return errors.New("cannot read current proxy configuration")
	}
	if c.LegacyImported {
		return nil
	}

	var raw string
	err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key='proxy_pool_entries'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errors.New("cannot read legacy proxy list")
	}
	c, err = mergeLegacyProxyPool(c, raw)
	if err != nil {
		return err
	}
	sealed, err := sealProxyPoolConfig(c)
	if err != nil {
		return errors.New("cannot encrypt imported proxy settings")
	}
	if hasConfig {
		_, err = tx.ExecContext(ctx, `UPDATE proxy_pool_config SET config=$1::jsonb, updated_at=now() WHERE id=1`, sealed)
	} else {
		// If a different application instance creates the row first, its
		// configuration wins. The next startup can retry the import.
		_, err = tx.ExecContext(ctx, `INSERT INTO proxy_pool_config(id, config) VALUES (1, $1::jsonb) ON CONFLICT (id) DO NOTHING`, sealed)
	}
	if err != nil {
		return errors.New("cannot save imported proxy settings")
	}
	if err := tx.Commit(); err != nil {
		return errors.New("cannot commit legacy proxy import")
	}
	return nil
}

func mergeLegacyProxyPool(c proxypool.Config, raw string) (proxypool.Config, error) {
	var legacy struct {
		Entries json.RawMessage `json:"entries"`
	}
	if json.Unmarshal([]byte(raw), &legacy) != nil || len(legacy.Entries) == 0 {
		return c, errors.New("legacy proxy list has an invalid format")
	}
	var entries []legacyProxyEntry
	if json.Unmarshal(legacy.Entries, &entries) != nil || len(entries) > proxypool.MaxNodes {
		return c, errors.New("legacy proxy list has invalid entries")
	}

	ids := make(map[string]bool, len(c.Nodes))
	routes := make(map[string]bool, len(c.Nodes))
	for _, node := range c.Nodes {
		ids[node.ID] = true
		routes[proxyRouteIdentity(node)] = true
	}
	oldIDs := make(map[string]bool, len(entries))
	var additions []proxypool.Node
	for i, entry := range entries {
		if entry.ID == "" || oldIDs[entry.ID] {
			return c, fmt.Errorf("legacy proxy entry %d has a missing or duplicate ID", i+1)
		}
		oldIDs[entry.ID] = true
		node, err := parseLegacyProxyNode(entry)
		if err != nil {
			return c, fmt.Errorf("legacy proxy entry %d has an unsupported endpoint or invalid fields", i+1)
		}
		route := proxyRouteIdentity(node)
		if ids[node.ID] || routes[route] {
			continue
		}
		// An already-running pool must not start using imported endpoints.
		node.Disabled = node.Disabled || c.Enabled
		additions = append(additions, node)
		ids[node.ID] = true
		routes[route] = true
	}
	if len(c.Nodes)+len(additions) > proxypool.MaxNodes {
		return c, errors.New("combined proxy list exceeds the node limit")
	}
	c.Nodes = append(append([]proxypool.Node{}, c.Nodes...), additions...)
	c.LegacyImported = true
	return c, nil
}

func parseLegacyProxyNode(entry legacyProxyEntry) (proxypool.Node, error) {
	u, err := url.Parse(strings.TrimSpace(entry.RawURL))
	if err != nil || u.Hostname() == "" {
		return proxypool.Node{}, errors.New("missing or invalid proxy URL")
	}
	port := u.Port()
	switch strings.ToLower(u.Scheme) {
	case "http":
		if port == "" {
			port = "80"
		}
	case "https":
		if port == "" {
			port = "443"
		}
	case "socks", "socks5", "socks5h":
		if port == "" {
			port = "1080"
		}
	default:
		return proxypool.Node{}, errors.New("unsupported proxy protocol")
	}

	// The old proxy URL used only the scheme and authority. Keep the display
	// name from the separate legacy field and ignore unrelated URI metadata.
	endpoint := &url.URL{Scheme: u.Scheme, Host: net.JoinHostPort(u.Hostname(), port), User: u.User}
	node, err := proxypool.ParseURI(endpoint.String())
	if err != nil {
		return proxypool.Node{}, err
	}
	node.ID = entry.ID
	if entry.Name != "" {
		node.Name = entry.Name
	}
	node.Disabled = !entry.Enabled || (entry.ProtocolAuto && entry.DetectedProtocol == "")

	check := proxypool.DefaultConfig()
	check.Nodes = []proxypool.Node{node}
	check, err = proxypool.Normalize(check)
	if err != nil {
		return proxypool.Node{}, err
	}
	return check.Nodes[0], nil
}

func proxyRouteIdentity(node proxypool.Node) string {
	identity, _ := json.Marshal([]any{node.Type, node.TLS, strings.ToLower(node.Server), node.Port, node.Username, node.Password, node.SNI})
	return string(identity)
}
