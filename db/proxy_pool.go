package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/hexsen929/openai/proxypool"
)

var colProxyPoolConfig = secretColumn{"proxy_pool_config", "config", true, ""}

// Serialize explicit saves before the singleton configuration row exists.
const proxyPoolConfigLock int64 = 7337741074

func init() { secretColumns = append(secretColumns, colProxyPoolConfig) }

func readProxyPoolConfig(ctx context.Context, tx *sql.Tx) (proxypool.Config, error) {
	c := proxypool.DefaultConfig()
	var raw string
	if err := tx.QueryRowContext(ctx, `SELECT config::text FROM proxy_pool_config WHERE id=1`).Scan(&raw); err != nil {
		if err == sql.ErrNoRows {
			return c, nil
		}
		return c, err
	}
	opened, err := openSecret(colProxyPoolConfig, raw)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(opened), &c); err != nil {
		return c, fmt.Errorf("invalid saved proxy-pool configuration")
	}
	return c, nil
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

// ProxyPoolConfig only reads the operator's saved pool. An absent pool stays
// disabled and empty; unrelated legacy settings never populate or enable it.
func (d *DB) ProxyPoolConfig(ctx context.Context) (proxypool.Config, error) {
	tx, err := d.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return proxypool.DefaultConfig(), err
	}
	defer tx.Rollback()
	return readProxyPoolConfig(ctx, tx)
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
	if err = writeProxyPoolConfig(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}
