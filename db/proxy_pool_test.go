package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hexsen929/openai/proxypool"
)

func TestProxyPoolConfigSealsAllCredentialsAndPreservesDefaultOff(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	var previous string
	readErr := d.QueryRow(`SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&previous)
	if readErr != nil && readErr != sql.ErrNoRows {
		t.Fatal(readErr)
	}
	t.Cleanup(func() {
		if readErr == sql.ErrNoRows {
			_, _ = d.Exec(`DELETE FROM proxy_pool_config WHERE id=1`)
		} else {
			_, _ = d.Exec(`INSERT INTO proxy_pool_config(id,config) VALUES(1,$1::jsonb) ON CONFLICT(id) DO UPDATE SET config=EXCLUDED.config`, previous)
		}
	})
	_, _ = d.Exec(`DELETE FROM proxy_pool_config WHERE id=1`)
	c, err := d.ProxyPoolConfig(context.Background())
	if err != nil || c.Enabled {
		t.Fatal("new proxy pool is not disabled by default")
	}
	c.Nodes = []proxypool.Node{{ID: "fixture", Name: "fixture", Type: "http", Server: "gateway.example", Port: 3128, Username: "synthetic-user", Password: "synthetic-password"}}
	c.Subscriptions = []proxypool.Subscription{{ID: "fixture-sub", Name: "fixture subscription", URL: "https://subscription.example/nodes?token=synthetic-private-token"}}
	if err = d.SaveProxyPoolConfig(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = d.QueryRow(`SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !isSealed(colProxyPoolConfig, stored) || strings.Contains(stored, "synthetic-user") || strings.Contains(stored, "synthetic-password") || strings.Contains(stored, "synthetic-private-token") {
		t.Fatal("proxy-pool credentials were stored in plaintext")
	}
	loaded, err := d.ProxyPoolConfig(context.Background())
	if err != nil || len(loaded.Nodes) != 1 || loaded.Nodes[0].Password != "synthetic-password" || len(loaded.Subscriptions) != 1 || loaded.Subscriptions[0].URL != c.Subscriptions[0].URL {
		t.Fatal("encrypted proxy-pool roundtrip failed")
	}
	view, _ := json.Marshal(proxypool.ViewNode(loaded.Nodes[0]))
	if strings.Contains(string(view), "synthetic-password") || strings.Contains(string(view), "synthetic-user") {
		t.Fatal("proxy node API view leaked credentials")
	}
	found := false
	for _, col := range secretColumns {
		if col == colProxyPoolConfig {
			found = true
		}
	}
	if !found {
		t.Fatal("proxy-pool column is missing from key-loss detection and backfill")
	}
}
