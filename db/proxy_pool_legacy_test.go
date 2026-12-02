package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/proxypool"
)

var legacyProxyFixtureKeys = []string{"proxy_pool_entries", "proxy_rotate_timed_enabled", "proxy_rotate_interval_seconds", "proxy_rotate_on_failure", "proxy_health_check_interval_seconds"}

func legacyProxyFixtureDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	type previousSetting struct {
		key, value string
		updated    time.Time
	}
	var saved []previousSetting
	for _, key := range legacyProxyFixtureKeys {
		var v previousSetting
		v.key = key
		err = d.QueryRow(`SELECT value,updated_at FROM settings WHERE key=$1`, key).Scan(&v.value, &v.updated)
		if err == nil {
			saved = append(saved, v)
		} else if err != sql.ErrNoRows {
			t.Fatal(err)
		}
	}
	var config string
	var updated time.Time
	configErr := d.QueryRow(`SELECT config::text,updated_at FROM proxy_pool_config WHERE id=1`).Scan(&config, &updated)
	if configErr != nil && configErr != sql.ErrNoRows {
		t.Fatal(configErr)
	}
	t.Cleanup(func() {
		for _, key := range legacyProxyFixtureKeys {
			if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, key); err != nil {
				t.Error(err)
			}
		}
		for _, v := range saved {
			if _, err := d.Exec(`INSERT INTO settings(key,value,updated_at) VALUES($1,$2,$3)`, v.key, v.value, v.updated); err != nil {
				t.Error(err)
			}
		}
		if _, err := d.Exec(`DELETE FROM proxy_pool_config WHERE id=1`); err != nil {
			t.Error(err)
		}
		if configErr == nil {
			if _, err := d.Exec(`INSERT INTO proxy_pool_config(id,config,updated_at) VALUES(1,$1::jsonb,$2)`, config, updated); err != nil {
				t.Error(err)
			}
		}
	})
	for _, key := range legacyProxyFixtureKeys {
		if _, err := d.Exec(`DELETE FROM settings WHERE key=$1`, key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Exec(`DELETE FROM proxy_pool_config WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	return d
}

func storeLegacyProxyFixture(t *testing.T, d *DB, raw string) {
	t.Helper()
	if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES('proxy_pool_entries',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		t.Fatal(err)
	}
}

func storeUnmarkedProxyFixture(t *testing.T, d *DB, c proxypool.Config) {
	t.Helper()
	tx, err := d.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = writeProxyPoolConfig(context.Background(), tx, c); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestProxyPoolLegacyImportPreservesDisabledNodesAndCredentials(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	legacy := `{"entries":[{"id":"old-http","raw_url":"credential-http","url":"https://***:***@gateway.example:8443","name":"old gateway","enabled":true},{"id":"old-socks","raw_url":"socks5://socks.example:1080","enabled":false},{"id":"old-auto","raw_url":"http://candidate.example:3128","enabled":true,"protocol_auto":true}],"active":"","disabled":true}`
	legacy = strings.ReplaceAll(legacy, "credential-http", (&url.URL{Scheme: "https", Host: "gateway.example:8443", User: url.UserPassword("synthetic-user", "synthetic:pass")}).String())
	storeLegacyProxyFixture(t, d, legacy)
	// The completion build may already have persisted its empty, disabled pool.
	storeUnmarkedProxyFixture(t, d, proxypool.DefaultConfig())
	c, err := d.ProxyPoolConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !c.LegacyImported || c.Enabled || len(c.Nodes) != 3 || c.Nodes[0].ID != "old-http" || c.Nodes[0].Username != "synthetic-user" || c.Nodes[0].Password != "synthetic:pass" || !c.Nodes[0].TLS || c.Nodes[0].Disabled || !c.Nodes[1].Disabled || !c.Nodes[2].Disabled {
		t.Fatal("legacy node identities, credentials or disabled state were not preserved")
	}
	var oldRaw, stored string
	if err = d.QueryRow(`SELECT value FROM settings WHERE key='proxy_pool_entries'`).Scan(&oldRaw); err != nil || oldRaw != legacy {
		t.Fatal("legacy source was changed")
	}
	if err = d.QueryRow(`SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !isSealed(colProxyPoolConfig, stored) || strings.Contains(stored, "synthetic-user") || strings.Contains(stored, "synthetic:pass") {
		t.Fatal("imported proxy credentials were not sealed")
	}
	c.Nodes = nil // An intentional later deletion must survive reload.
	if err = d.SaveProxyPoolConfig(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	again, err := d.ProxyPoolConfig(context.Background())
	if err != nil || len(again.Nodes) != 0 || !again.LegacyImported {
		t.Fatal("deleted legacy nodes were resurrected on reload")
	}
}

func TestProxyPoolLegacyImportKeepsNewerOperatorSettings(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	storeLegacyProxyFixture(t, d, strings.ReplaceAll(`{"entries":[{"id":"operator-node","raw_url":"http://old.example:3128","enabled":true},{"id":"same-route","raw_url":"http://new.example:3128","enabled":true},{"id":"additional","raw_url":"credential-socks","enabled":true}],"active":"additional","disabled":true}`, "credential-socks", (&url.URL{Scheme: "socks5", Host: "new-socks.example:1080", User: url.UserPassword("test-user", "test-pass")}).String()))
	c := proxypool.DefaultConfig()
	c.Enabled, c.Auto, c.PinnedID = true, true, "operator-node"
	c.HealthURL, c.RotateSeconds, c.HealthIntervalSeconds = "https://health.example/custom", 90, 120
	c.Nodes = []proxypool.Node{{ID: "operator-node", Name: "current", Type: "http", Server: "new.example", Port: 3128}}
	storeUnmarkedProxyFixture(t, d, c)
	got, err := d.ProxyPoolConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || !got.Auto || got.PinnedID != "operator-node" || got.HealthURL != c.HealthURL || got.RotateSeconds != 90 || got.HealthIntervalSeconds != 120 || len(got.Nodes) != 2 || got.Nodes[0] != c.Nodes[0] || got.Nodes[1].ID != "additional" {
		t.Fatal("legacy merge replaced operator settings or duplicated an existing route")
	}
	// Saving a caller's stale false marker must not clear the durable marker.
	got.Nodes, got.LegacyImported = nil, false
	if err = d.SaveProxyPoolConfig(context.Background(), got); err != nil {
		t.Fatal(err)
	}
	got, err = d.ProxyPoolConfig(context.Background())
	if err != nil || !got.LegacyImported || len(got.Nodes) != 0 {
		t.Fatal("ordinary save downgraded the migration marker")
	}
}

func TestProxyPoolLegacyImportRestoresSelectionAndRotationWithoutNewConfig(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	storeLegacyProxyFixture(t, d, `{"entries":[{"id":"first","raw_url":"http://one.example","enabled":true},{"id":"active","raw_url":"socks5://two.example","enabled":true}],"active":"active","disabled":false}`)
	for key, value := range map[string]string{"proxy_rotate_timed_enabled": "true", "proxy_rotate_interval_seconds": "3", "proxy_rotate_on_failure": "false", "proxy_health_check_interval_seconds": "30"} {
		if _, err := d.Exec(`INSERT INTO settings(key,value) VALUES($1,$2)`, key, value); err != nil {
			t.Fatal(err)
		}
	}
	c, err := d.ProxyPoolConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !c.Enabled || !c.Auto || c.RotateSeconds != 10 || c.HealthIntervalSeconds != 30 || c.PinnedID != "" || len(c.Nodes) != 2 || c.Nodes[0].ID != "active" || c.Nodes[0].Port != 1080 || c.Nodes[1].Port != 80 {
		t.Fatal("first import lost active selection, rotation, or enabled state")
	}
}

func TestProxyPoolLegacyImportInvalidSourceIsAtomicAndSecretFree(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	const private = "synthetic-private-password"
	storeLegacyProxyFixture(t, d, `{"entries":[{"id":"valid","raw_url":"http://user:`+private+`@good.example:3128","enabled":true},{"id":"bad","raw_url":"ftp://user:`+private+`@bad.example:21","enabled":true}],"disabled":true}`)
	_, err := d.ProxyPoolConfig(context.Background())
	if err == nil || strings.Contains(err.Error(), private) || strings.Contains(err.Error(), "bad.example") {
		t.Fatal("invalid legacy record did not return a secret-free error")
	}
	var count int
	if err = d.QueryRow(`SELECT count(*) FROM proxy_pool_config`).Scan(&count); err != nil || count != 0 {
		t.Fatal("invalid source partially wrote the new configuration")
	}
	storeLegacyProxyFixture(t, d, `{"entries":[{"id":"masked","url":"http://***:***@gateway.example:3128","enabled":true}],"disabled":true}`)
	if _, err = d.ProxyPoolConfig(context.Background()); err == nil {
		t.Fatal("masked display URL was imported as usable credentials")
	}
}

func TestProxyPoolLegacyImportConcurrentReadsCommitOnce(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	storeLegacyProxyFixture(t, d, `{"entries":[{"id":"one","raw_url":"socks5://fixture.example:1080","enabled":true}],"disabled":true}`)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := d.ProxyPoolConfig(context.Background())
			if err == nil && (!c.LegacyImported || len(c.Nodes) != 1 || c.Nodes[0].ID != "one") {
				err = sql.ErrNoRows
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var raw string
	if err := d.QueryRow(`SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	opened, err := openSecret(colProxyPoolConfig, raw)
	if err != nil {
		t.Fatal(err)
	}
	var c proxypool.Config
	if json.Unmarshal([]byte(opened), &c) != nil || len(c.Nodes) != 1 || !c.LegacyImported {
		t.Fatal("concurrent import did not persist exactly one node")
	}
}
