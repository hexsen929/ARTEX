package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/proxypool"
)

func TestLegacyProxyPoolImportPreservesDisabledStateAndSource(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		if os.Getenv("ARTEX_PG_DSN") != "" {
			t.Fatal("configured test database could not be opened")
		}
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	ctx := context.Background()
	var oldConfig, oldLegacy string
	configErr := d.QueryRow("SELECT config::text FROM proxy_pool_config WHERE id=1").Scan(&oldConfig)
	legacyErr := d.QueryRow("SELECT value FROM settings WHERE key='proxy_pool_entries'").Scan(&oldLegacy)
	for _, readErr := range []error{configErr, legacyErr} {
		if readErr != nil && readErr != sql.ErrNoRows {
			t.Fatal(readErr)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := d.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		exec("DELETE FROM proxy_pool_config WHERE id=1")
		exec("DELETE FROM settings WHERE key='proxy_pool_entries'")
		if configErr == nil {
			exec("INSERT INTO proxy_pool_config(id,config) VALUES (1,$1::jsonb)", oldConfig)
		}
		if legacyErr == nil {
			exec("INSERT INTO settings(key,value) VALUES ('proxy_pool_entries',$1)", oldLegacy)
		}
	})
	endpoint := (&url.URL{Scheme: "socks5", Host: "fixture.example", User: url.UserPassword("fixture-user", "fixture-pass")}).String()
	source := `{"disabled":true,"entries":[{"id":"legacy-socks","raw_url":"` + endpoint + `","enabled":false,"protocol_auto":true,"detected_protocol":"socks5"}]}`
	exec("DELETE FROM proxy_pool_config WHERE id=1")
	exec("INSERT INTO settings(key,value) VALUES ('proxy_pool_entries',$1) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value", source)
	base := proxypool.DefaultConfig()
	base.HealthIntervalSeconds = 90
	if err := d.SaveProxyPoolConfig(ctx, base); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := d.ImportLegacyProxyPool(ctx); err != nil {
			t.Fatal(err)
		}
	}
	config, err := d.ProxyPoolConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if config.Enabled || config.Auto || !config.LegacyImported || config.HealthIntervalSeconds != 90 || len(config.Nodes) != 1 {
		t.Fatal("legacy import changed pool settings or did not restore exactly one node")
	}
	node := config.Nodes[0]
	if node.ID != "legacy-socks" || node.Type != "socks5" || node.Port != 1080 ||
		!node.Disabled || node.Username != "fixture-user" || node.Password != "fixture-pass" {
		t.Fatal("legacy node endpoint, credentials, or disabled state changed")
	}
	var sealed, legacy string
	if err := d.QueryRow("SELECT config::text FROM proxy_pool_config WHERE id=1").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow("SELECT value FROM settings WHERE key='proxy_pool_entries'").Scan(&legacy); err != nil {
		t.Fatal(err)
	}
	if !isSealed(colProxyPoolConfig, sealed) || strings.Contains(sealed, "fixture-pass") || legacy != source {
		t.Fatal("new configuration was not sealed or legacy source changed")
	}
	view, err := json.Marshal(proxypool.ViewNode(node))
	if err != nil || strings.Contains(string(view), "fixture-user") || strings.Contains(string(view), "fixture-pass") {
		t.Fatal("node projection exposed credentials")
	}
	config.Nodes = nil
	if err := d.SaveProxyPoolConfig(ctx, config); err != nil {
		t.Fatal(err)
	}
	if err := d.ImportLegacyProxyPool(ctx); err != nil {
		t.Fatal(err)
	}
	config, err = d.ProxyPoolConfig(ctx)
	if err != nil || !config.LegacyImported || len(config.Nodes) != 0 {
		t.Fatal("restart would restore a deliberately removed node")
	}
}

func TestMergeLegacyProxyPoolProtectsCurrentSettings(t *testing.T) {
	base := proxypool.DefaultConfig()
	base.Nodes = []proxypool.Node{{ID: "existing", Name: "current", Type: "http", TLS: true, Server: "current.example", Port: 443}}
	base.Enabled = true
	base.PinnedID = "existing"
	raw := `{"active":"new","entries":[
	  {"id":"different-id","name":"previous display name","raw_url":"https://CURRENT.EXAMPLE","enabled":true},
	  {"id":"existing","raw_url":"http://other.example","enabled":true},
	  {"id":"new","raw_url":"http://new.example","enabled":true}
	]}`
	config, err := mergeLegacyProxyPool(base, raw)
	if err != nil || !config.Enabled || config.PinnedID != "existing" ||
		len(config.Nodes) != 2 || config.Nodes[0] != base.Nodes[0] ||
		config.Nodes[1].ID != "new" || !config.Nodes[1].Disabled {
		t.Fatal("import overrode current settings, added duplicates or activated a new endpoint")
	}
	badEndpoint := (&url.URL{Scheme: "ftp", Host: "fixture.example", User: url.UserPassword("fixture-user", "fixture-pass")}).String()
	config, err = mergeLegacyProxyPool(base, `{"entries":[{"id":"bad","raw_url":"`+badEndpoint+`","enabled":true}]}`)
	if err == nil || strings.Contains(err.Error(), "fixture-pass") || config.LegacyImported || len(config.Nodes) != 1 {
		t.Fatal("invalid input changed config or exposed private input")
	}
}
