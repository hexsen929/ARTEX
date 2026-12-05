package db

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/hexsen929/openai/proxypool"
)

func legacyProxyFixtureDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(scratchDSN(t, "proxy_pool_no_import"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func storeLegacyProxyFixture(t *testing.T, d *DB, raw string) {
	t.Helper()
	for key, value := range map[string]string{
		"proxy_pool_entries":                  raw,
		"proxy_rotate_timed_enabled":          "true",
		"proxy_rotate_interval_seconds":       "15",
		"proxy_rotate_on_failure":             "true",
		"proxy_health_check_interval_seconds": "30",
	} {
		if _, err := d.Exec(`INSERT INTO settings(key,value,updated_at) VALUES($1,$2,'2026-12-01 01:02:03Z') ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=EXCLUDED.updated_at`, key, value); err != nil {
			t.Fatal(err)
		}
	}
}

func legacyProxySettingsJSON(t *testing.T, d *DB) string {
	t.Helper()
	var raw string
	if err := d.QueryRow(`SELECT COALESCE(jsonb_agg(to_jsonb(s) ORDER BY key),'[]'::jsonb)::text FROM settings s WHERE key IN ('proxy_pool_entries','proxy_rotate_timed_enabled','proxy_rotate_interval_seconds','proxy_rotate_on_failure','proxy_health_check_interval_seconds')`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func proxyPoolRowsJSON(t *testing.T, d *DB) string {
	t.Helper()
	var raw string
	if err := d.QueryRow(`SELECT COALESCE(jsonb_agg(to_jsonb(c) ORDER BY id),'[]'::jsonb)::text FROM proxy_pool_config c`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestProxyPoolReadNeverImportsLegacySettings(t *testing.T) {
	for name, raw := range map[string]string{
		"enabled":  `{"entries":[{"id":"old-http","raw_url":"http://legacy.example:3128","enabled":true}],"active":"old-http","disabled":false}`,
		"disabled": `{"entries":[{"id":"old-socks","raw_url":"socks5://legacy.example:1080","enabled":false}],"disabled":true}`,
		"empty":    `{"entries":[],"disabled":false}`,
		"invalid":  `{"entries":[{"raw_url":"invalid legacy configuration"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			d := legacyProxyFixtureDB(t)
			storeLegacyProxyFixture(t, d, raw)
			before := legacyProxySettingsJSON(t, d)
			for range 2 {
				got, err := d.ProxyPoolConfig(t.Context())
				if err != nil || !reflect.DeepEqual(got, proxypool.DefaultConfig()) {
					t.Fatalf("old settings changed an absent pool: %+v %v", got, err)
				}
			}
			if got := proxyPoolRowsJSON(t, d); got != "[]" {
				t.Fatal("reading an absent pool wrote a configuration")
			}
			if legacyProxySettingsJSON(t, d) != before {
				t.Fatal("reading the pool changed legacy settings or their timestamps")
			}
		})
	}
}

func TestProxyPoolSaveStoresOnlyCallerConfiguration(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	storeLegacyProxyFixture(t, d, `{"entries":[{"id":"legacy","raw_url":"http://legacy.example:3128","enabled":true}],"active":"legacy","disabled":false}`)
	before := legacyProxySettingsJSON(t, d)
	want := proxypool.DefaultConfig()
	want.Nodes = []proxypool.Node{{ID: "operator", Name: "Explicit operator node", Type: "socks5", Server: "operator.example", Port: 1080, Username: "synthetic-user", Password: "synthetic-password", Disabled: true}}
	want.Auto, want.RotateSeconds = true, 120
	if err := d.SaveProxyPoolConfig(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	got, err := d.ProxyPoolConfig(t.Context())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("explicit save merged old nodes or settings: %+v %v", got, err)
	}
	if legacyProxySettingsJSON(t, d) != before {
		t.Fatal("explicit save changed legacy settings")
	}
}

func TestProxyPoolExistingConfigurationAndDeletionsStayOperatorOwned(t *testing.T) {
	for _, marked := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy_marker_%t", marked), func(t *testing.T) {
			d := legacyProxyFixtureDB(t)
			storeLegacyProxyFixture(t, d, `{"entries":[{"id":"additional","raw_url":"http://legacy.example:3128","enabled":true}],"disabled":false}`)
			legacyBefore := legacyProxySettingsJSON(t, d)
			want := proxypool.DefaultConfig()
			want.Enabled, want.Auto, want.LegacyImported = true, true, marked
			want.PinnedID, want.HealthURL = "operator", "https://health.example/custom"
			want.Nodes = []proxypool.Node{{ID: "operator", Name: "Operator-owned node", Type: "http", Server: "operator.example", Port: 3128}}
			// Seed the previous on-disk format independently of the public save.
			tx, err := d.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if err := writeProxyPoolConfig(t.Context(), tx, want); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			storedBefore := proxyPoolRowsJSON(t, d)
			got, err := d.ProxyPoolConfig(t.Context())
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("existing saved pool was changed: %+v %v", got, err)
			}
			if proxyPoolRowsJSON(t, d) != storedBefore {
				t.Fatal("read changed stored ciphertext or its timestamp")
			}
			want.Nodes, want.PinnedID, want.Enabled, want.LegacyImported = nil, "", false, false
			if err := d.SaveProxyPoolConfig(t.Context(), want); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				got, err := d.ProxyPoolConfig(t.Context())
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("deleted nodes or migration metadata were restored: %+v %v", got, err)
				}
			}
			if legacyProxySettingsJSON(t, d) != legacyBefore {
				t.Fatal("editing the saved pool changed legacy settings")
			}
		})
	}
}

func TestProxyPoolConcurrentReadsNeverPersistLegacySettings(t *testing.T) {
	d := legacyProxyFixtureDB(t)
	storeLegacyProxyFixture(t, d, `{"entries":[{"id":"legacy","raw_url":"socks5://legacy.example:1080","enabled":true}],"disabled":false}`)
	before := legacyProxySettingsJSON(t, d)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := d.ProxyPoolConfig(context.Background())
			if err == nil && !reflect.DeepEqual(got, proxypool.DefaultConfig()) {
				err = fmt.Errorf("concurrent read changed the default pool")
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
	if proxyPoolRowsJSON(t, d) != "[]" || legacyProxySettingsJSON(t, d) != before {
		t.Fatal("concurrent reads wrote the pool or changed legacy settings")
	}
}
