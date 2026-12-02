package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/artex/proxypool"
)

var colProxyPoolConfig = secretColumn{"proxy_pool_config", "config", true, ""}

func init() { secretColumns = append(secretColumns, colProxyPoolConfig) }

func (d *DB) ProxyPoolConfig(ctx context.Context) (proxypool.Config, error) {
	c := proxypool.DefaultConfig()
	var raw string
	if err := d.QueryRowContext(ctx, `SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return c, nil
		}
		return c, err
	}
	return decodeProxyPoolConfig(raw)
}

func decodeProxyPoolConfig(raw string) (proxypool.Config, error) {
	c := proxypool.DefaultConfig()
	opened, err := openSecret(colProxyPoolConfig, raw)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(opened), &c); err != nil {
		return c, fmt.Errorf("invalid saved proxy-pool configuration")
	}
	return c, nil
}

func (d *DB) SaveProxyPoolConfig(ctx context.Context, c proxypool.Config) error {
	sealed, err := sealProxyPoolConfig(c)
	if err != nil {
		return err
	}
	_, err = d.ExecContext(ctx, `INSERT INTO proxy_pool_config(id,config) VALUES(1,$1::jsonb) ON CONFLICT(id) DO UPDATE SET config=EXCLUDED.config, updated_at=now()`, sealed)
	return err
}

func sealProxyPoolConfig(c proxypool.Config) (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	return sealSecret(colProxyPoolConfig, string(raw))
}
