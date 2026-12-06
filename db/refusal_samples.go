package db

// 破甲第三层：拒答样本落库。
//
// 目的是闭环 —— 前两层挡不住的拒答，把原文、命中词、轮次记下来，
// 运营在控制台看到具体是哪句话触发的，补进规则表，下次第一层就挡住了。
// 没有这一步，破甲永远只能靠"猜哪些词敏感"。

const refusalSamplesSchema = `
CREATE TABLE IF NOT EXISTS refusal_samples (
    id         BIGSERIAL PRIMARY KEY,
    text_head  TEXT        NOT NULL,
    hits       TEXT[]      NOT NULL DEFAULT '{}',
    rounds     INTEGER     NOT NULL DEFAULT 0,
    model      TEXT        NOT NULL DEFAULT '',
    agent_key  TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS refusal_samples_created_idx ON refusal_samples(created_at DESC);
`

// EnsureRefusalSamplesTable 建 refusal_samples 表。幂等，启动时调一次。
func (d *DB) EnsureRefusalSamplesTable() error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := coordinateWithSchemaMigration(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(refusalSamplesSchema); err != nil {
		return err
	}
	return tx.Commit()
}

// RefusalSampleRow 是一条落库的拒答样本。
type RefusalSampleRow struct {
	ID        int64    `json:"id"`
	TextHead  string   `json:"text_head"`
	Hits      []string `json:"hits"`
	Rounds    int      `json:"rounds"`
	Model     string   `json:"model"`
	AgentKey  string   `json:"agent_key"`
	CreatedAt string   `json:"created_at"`
}

// InsertRefusalSample 追加一条样本。Best-effort：调用方失败只记日志，
// 不能因为写样本失败而影响主流程（拒答处理本身已经在关键路径上了）。
func (d *DB) InsertRefusalSample(textHead string, hits []string, rounds int, model, agentKey string) error {
	if len(hits) == 0 {
		hits = []string{}
	}
	_, err := d.Exec(`
INSERT INTO refusal_samples(text_head, hits, rounds, model, agent_key)
VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''))`,
		textHead, hits, rounds, model, agentKey)
	return err
}

// ListRefusalSamples 取最近的样本。
//
// 注意 hits 是 TEXT[]：database/sql 的 Scan 对数组类型支持不好，
// 直接扫进 []string 会静默失败（表现为接口一直返回空列表）。
// 这里用 array_to_string 在 SQL 侧拼成一个串，再用 Unit Separator
// (\x1f) 切 —— 不用逗号是因为命中的词本身可能带逗号。
func (d *DB) ListRefusalSamples(limit int) ([]RefusalSampleRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.Query(`
SELECT id, text_head, array_to_string(hits, E'\x1f') AS hits_joined,
       rounds, COALESCE(model,''), COALESCE(agent_key,''),
       to_char(created_at, 'YYYY-MM-DD HH24:MI:SS')
FROM refusal_samples
ORDER BY created_at DESC
LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]RefusalSampleRow, 0, limit)
	for rows.Next() {
		var r RefusalSampleRow
		var joined string
		if err := rows.Scan(&r.ID, &r.TextHead, &joined, &r.Rounds, &r.Model, &r.AgentKey, &r.CreatedAt); err != nil {
			return nil, err
		}
		if joined != "" {
			r.Hits = splitUnitSep(joined)
		} else {
			r.Hits = []string{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// splitUnitSep 按 \x1f 切分。空串返回 nil。
func splitUnitSep(s string) []string {
	out := make([]string, 0, 4)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1f {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// CountRefusalSamplesToday 返回今日落库条数，给面板显示。
func (d *DB) CountRefusalSamplesToday() (int64, error) {
	var n int64
	err := d.QueryRow(`
SELECT COUNT(*) FROM refusal_samples WHERE created_at >= date_trunc('day', now())`).Scan(&n)
	return n, err
}
