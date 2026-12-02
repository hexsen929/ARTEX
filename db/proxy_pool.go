package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/proxypool"
)

var colProxyPoolConfig = secretColumn{"proxy_pool_config", "config", true, ""}

// Serialize the first legacy import with ordinary saves. A row lock alone is
// insufficient before the singleton configuration row has been created.
const proxyPoolConfigLock int64 = 7337741074

func init() { secretColumns = append(secretColumns, colProxyPoolConfig) }

func readProxyPoolConfig(ctx context.Context, tx *sql.Tx) (proxypool.Config, bool, error) {
	c := proxypool.DefaultConfig()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return c, false, nil
		}
		return c, false, err
	}
	opened, err := openSecret(colProxyPoolConfig, raw)
	if err != nil {
		return c, true, err
	}
	if err = json.Unmarshal([]byte(opened), &c); err != nil {
		return c, true, fmt.Errorf("invalid saved proxy-pool configuration")
	}
	return c, true, nil
}

func writeProxyPoolConfig(ctx context.Context, tx *sql.Tx, c proxypool.Config) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	sealed, err := sealSecret(colProxyPoolConfig, string(raw))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO proxy_pool_config(id,config) VALUES(1,$1::jsonb) ON CONFLICT(id) DO UPDATE SET config=EXCLUDED.config, updated_at=now()`, sealed)
	return err
}

// ProxyPoolConfig imports the old HTTP/SOCKS node collection once, without
// removing or rewriting it. The encrypted marker also preserves intentional
// deletions: an old node is never resurrected on the next application start.
func (d *DB) ProxyPoolConfig(ctx context.Context) (proxypool.Config, error) {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return proxypool.DefaultConfig(), err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, proxyPoolConfigLock); err != nil {
		return proxypool.DefaultConfig(), err
	}
	c, exists, err := readProxyPoolConfig(ctx, tx)
	if err != nil {
		return c, err
	}
	if !c.LegacyImported {
		var imported bool
		c, imported, err = importLegacyProxyPool(ctx, tx, c, exists)
		if err != nil {
			return c, err
		}
		if imported {
			if err = writeProxyPoolConfig(ctx, tx, c); err != nil {
				return c, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return c, err
	}
	return c, nil
}

func (d *DB) SaveProxyPoolConfig(ctx context.Context, c proxypool.Config) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, proxyPoolConfigLock); err != nil {
		return err
	}
	old, _, err := readProxyPoolConfig(ctx, tx)
	if err != nil {
		return err
	}
	if old.LegacyImported {
		c.LegacyImported = true
	} else if !c.LegacyImported {
		// A caller saving a fresh configuration still owns its chosen settings.
		// Missing old nodes may be appended, but never enable or repin that save.
		c, _, err = importLegacyProxyPool(ctx, tx, c, true)
		if err != nil {
			return err
		}
		c.LegacyImported = true
	}
	if err = writeProxyPoolConfig(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

type legacyProxyPool struct {
	Entries []struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		Remark           string `json:"remark"`
		RawURL           string `json:"raw_url"`
		URL              string `json:"url"`
		Enabled          bool   `json:"enabled"`
		ProtocolAuto     bool   `json:"protocol_auto"`
		DetectedProtocol string `json:"detected_protocol"`
	} `json:"entries"`
	Active   string `json:"active"`
	Disabled bool   `json:"disabled"`
}

func importLegacyProxyPool(ctx context.Context, tx *sql.Tx, c proxypool.Config, exists bool) (proxypool.Config, bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT key,value FROM settings WHERE key IN ('proxy_pool_entries','proxy_rotate_timed_enabled','proxy_rotate_interval_seconds','proxy_rotate_on_failure','proxy_health_check_interval_seconds')`)
	if err != nil {
		return c, false, err
	}
	settings := map[string]string{}
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			rows.Close()
			return c, false, err
		}
		settings[k] = v
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return c, false, err
	}
	raw, present := settings["proxy_pool_entries"]
	if !present {
		return c, false, nil
	}
	var shape map[string]json.RawMessage
	var legacy legacyProxyPool
	if json.Unmarshal([]byte(raw), &shape) != nil || shape == nil || shape["entries"] == nil || json.Unmarshal([]byte(raw), &legacy) != nil {
		return c, false, fmt.Errorf("saved legacy proxy pool is invalid; previous configuration retained")
	}
	if len(legacy.Entries) > proxypool.MaxNodes {
		return c, false, fmt.Errorf("saved legacy proxy pool is too large; previous configuration retained")
	}
	seenIDs := map[string]bool{}
	seenRoutes := map[string]bool{}
	for _, n := range c.Nodes {
		seenIDs[n.ID] = true
		seenRoutes[proxyPoolRouteIdentity(n)] = true
	}
	appended := []proxypool.Node{}
	oldIDs := map[string]bool{}
	for i, e := range legacy.Entries {
		if e.ID == "" || oldIDs[e.ID] {
			return c, false, fmt.Errorf("legacy proxy member %d has an invalid or duplicate id", i+1)
		}
		oldIDs[e.ID] = true
		rawURL := strings.TrimSpace(e.RawURL)
		if rawURL == "" {
			rawURL = strings.TrimSpace(e.URL)
			if strings.Contains(rawURL, "***") || strings.Contains(rawURL, "••") || strings.Contains(strings.ToLower(rawURL), "%2a%2a%2a") {
				return c, false, fmt.Errorf("legacy proxy member %d lacks its unmasked endpoint", i+1)
			}
		}
		legacyURL, parseErr := legacyProxyURI(rawURL)
		if parseErr != nil {
			return c, false, fmt.Errorf("legacy proxy member %d has an invalid endpoint", i+1)
		}
		n, parseErr := proxypool.ParseURI(legacyURL)
		if parseErr != nil || (n.Type != "http" && n.Type != "socks5") {
			return c, false, fmt.Errorf("legacy proxy member %d has an invalid endpoint", i+1)
		}
		n.ID = e.ID
		if e.Name != "" {
			n.Name = e.Name
		} else if e.Remark != "" {
			n.Name = e.Remark
		}
		n.Disabled = !e.Enabled || (e.ProtocolAuto && strings.TrimSpace(e.DetectedProtocol) == "")
		fixture := proxypool.DefaultConfig()
		fixture.Nodes = []proxypool.Node{n}
		checked, parseErr := proxypool.Normalize(fixture)
		if parseErr != nil {
			return c, false, fmt.Errorf("legacy proxy member %d has invalid stored options", i+1)
		}
		n = checked.Nodes[0]
		route := proxyPoolRouteIdentity(n)
		// The current operator-owned record wins either identity collision.
		if seenIDs[n.ID] || seenRoutes[route] {
			continue
		}
		seenIDs[n.ID], seenRoutes[route] = true, true
		appended = append(appended, n)
	}
	if len(c.Nodes)+len(appended) > proxypool.MaxNodes {
		return c, false, fmt.Errorf("combined proxy pool is too large; previous configuration retained")
	}
	if !exists {
		c.Auto = legacyProxyBool(settings, "proxy_rotate_on_failure", true) || legacyProxyBool(settings, "proxy_rotate_timed_enabled", false)
		if legacyProxyBool(settings, "proxy_rotate_timed_enabled", false) {
			c.RotateSeconds = legacyProxyInterval(settings, "proxy_rotate_interval_seconds", 30, 10, 86400)
		}
		c.HealthIntervalSeconds = legacyProxyInterval(settings, "proxy_health_check_interval_seconds", 30, 10, 3600)
		// Start with the previous active member, while retaining automatic
		// failover/rotation. Pinning it would silently disable timed rotation.
		for i, n := range appended {
			if n.ID == legacy.Active && !n.Disabled {
				appended[0], appended[i] = appended[i], appended[0]
				break
			}
		}
		for _, n := range appended {
			if !n.Disabled && !legacy.Disabled {
				c.Enabled = true
				break
			}
		}
	}
	c.Nodes = append(append([]proxypool.Node{}, c.Nodes...), appended...)
	c.LegacyImported = true
	return c, true, nil
}

// Compare the effective connection, excluding display names and credentials
// rotation metadata. This value stays in memory and is never an API projection.
func proxyPoolRouteIdentity(n proxypool.Node) string {
	raw, _ := json.Marshal([]any{n.Type, strings.ToLower(n.Server), n.Port, n.Username, n.Password, n.TLS, n.SNI})
	return string(raw)
}

func legacyProxyBool(settings map[string]string, key string, fallback bool) bool {
	v, present := settings[key]
	if !present {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return b
}

func legacyProxyInterval(settings map[string]string, key string, fallback, min, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(settings[key]))
	if err != nil {
		n = fallback
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// The previous proxy URL validator accepted conventional omitted ports. Supply
// those defaults before passing an old value into the stricter node parser.
func legacyProxyURI(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid legacy proxy endpoint")
	}
	if u.Port() == "" {
		port := ""
		switch strings.ToLower(u.Scheme) {
		case "http":
			port = "80"
		case "https":
			port = "443"
		case "socks5", "socks5h", "socks":
			port = "1080"
		default:
			return "", fmt.Errorf("invalid legacy proxy protocol")
		}
		u.Host = net.JoinHostPort(u.Hostname(), port)
	}
	return u.String(), nil
}
