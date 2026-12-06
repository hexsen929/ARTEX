package db

// 词表扩展规则表。
//
// 内置的 131 条写在 goaltext/normalize.go 里，改一条要重编译。这张表让规则
// 可以在线增删 —— 尤其是让 AI 从拒答样本里提炼出来的新规则能立刻生效，
// 不用等发版。

const goaltextRulesSchema = `
CREATE TABLE IF NOT EXISTS goaltext_rules (
    id         BIGSERIAL PRIMARY KEY,
    from_text  TEXT        NOT NULL UNIQUE,
    to_text    TEXT        NOT NULL,
    enabled    BOOLEAN     NOT NULL DEFAULT TRUE,
    note       TEXT        NOT NULL DEFAULT '',
    source     TEXT        NOT NULL DEFAULT 'manual',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS goaltext_rules_enabled_idx ON goaltext_rules(enabled);
`

// EnsureGoaltextRulesTable 建表。幂等，启动时调一次。
func (d *DB) EnsureGoaltextRulesTable() error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := coordinateWithSchemaMigration(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(goaltextRulesSchema); err != nil {
		return err
	}
	return tx.Commit()
}

// GoaltextRuleRow 是一条扩展规则。
type GoaltextRuleRow struct {
	ID      int64  `json:"id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Enabled bool   `json:"enabled"`
	Note    string `json:"note"`
	Source  string `json:"source"` // manual | ai
	Created string `json:"created_at"`
}

// ListGoaltextRules 取全部规则（含禁用的，供面板管理）。
func (d *DB) ListGoaltextRules() ([]GoaltextRuleRow, error) {
	rows, err := d.Query(`
SELECT id, from_text, to_text, enabled, COALESCE(note,''), COALESCE(source,'manual'),
       to_char(created_at, 'YYYY-MM-DD HH24:MI:SS')
FROM goaltext_rules
ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]GoaltextRuleRow, 0, 64)
	for rows.Next() {
		var r GoaltextRuleRow
		if err := rows.Scan(&r.ID, &r.From, &r.To, &r.Enabled, &r.Note, &r.Source, &r.Created); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EnabledGoaltextRules 只取启用的，供 goaltext.SetExtraRules 注入。
func (d *DB) EnabledGoaltextRules() ([][2]string, error) {
	rows, err := d.Query(`SELECT from_text, to_text FROM goaltext_rules WHERE enabled ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([][2]string, 0, 64)
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out = append(out, [2]string{a, b})
	}
	return out, rows.Err()
}

// UpsertGoaltextRule 新增或更新一条规则（按 from_text 唯一键）。
// source 标记来源：manual（人工）或 ai（AI 提炼）。
func (d *DB) UpsertGoaltextRule(from, to, note, source string) error {
	if source == "" {
		source = "manual"
	}
	_, err := d.Exec(`
INSERT INTO goaltext_rules(from_text, to_text, note, source)
VALUES ($1, $2, $3, $4)
ON CONFLICT (from_text) DO UPDATE
SET to_text = EXCLUDED.to_text,
    note    = EXCLUDED.note,
    source  = EXCLUDED.source,
    enabled = TRUE`, from, to, note, source)
	return err
}

// SetGoaltextRuleEnabled 启停一条规则。
func (d *DB) SetGoaltextRuleEnabled(id int64, enabled bool) error {
	_, err := d.Exec(`UPDATE goaltext_rules SET enabled = $2 WHERE id = $1`, id, enabled)
	return err
}

// DeleteGoaltextRule 删除一条规则。
func (d *DB) DeleteGoaltextRule(id int64) error {
	_, err := d.Exec(`DELETE FROM goaltext_rules WHERE id = $1`, id)
	return err
}
