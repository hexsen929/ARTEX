package db

import (
	"errors"
	"time"
)

// ErrArmorPresetNotFound 表示按 id 更新/读取时预设不存在。
var ErrArmorPresetNotFound = errors.New("armor preset not found")

// ArmorPreset 是破甲模式的一份自定义预设文本。
type ArmorPreset struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Text      string    `json:"text,omitempty"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListArmorPresets 按更新时间倒序返回预设（列表不带正文，避免把几十 KB 全塞给页面）。
func (d *DB) ListArmorPresets() ([]*ArmorPreset, error) {
	rows, err := d.Query(`SELECT id, name, char_length(text), created_at, updated_at
		FROM armor_presets ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*ArmorPreset{}
	for rows.Next() {
		var p ArmorPreset
		if err := rows.Scan(&p.ID, &p.Name, &p.Size, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// UpsertArmorPreset 按名称新增或覆盖一份预设，返回带正文的记录。
func (d *DB) UpsertArmorPreset(name, text string) (*ArmorPreset, error) {
	var p ArmorPreset
	err := d.QueryRow(`
INSERT INTO armor_presets(name, text) VALUES ($1,$2)
ON CONFLICT (name) DO UPDATE SET text=EXCLUDED.text, updated_at=now()
RETURNING id, name, text, char_length(text), created_at, updated_at`, name, text).
		Scan(&p.ID, &p.Name, &p.Text, &p.Size, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// GetArmorPreset 按 id 取一份预设（含正文）。
func (d *DB) GetArmorPreset(id int64) (*ArmorPreset, error) {
	var p ArmorPreset
	err := d.QueryRow(`SELECT id, name, text, char_length(text), created_at, updated_at
		FROM armor_presets WHERE id=$1`, id).
		Scan(&p.ID, &p.Name, &p.Text, &p.Size, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// UpdateArmorPreset 按 id 修改名称与正文；名称冲突由调用方处理（PG 23505）。
func (d *DB) UpdateArmorPreset(id int64, name, text string) (*ArmorPreset, error) {
	res, err := d.Exec(`UPDATE armor_presets SET name=$2, text=$3, updated_at=now() WHERE id=$1`, id, name, text)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrArmorPresetNotFound
	}
	return d.GetArmorPreset(id)
}

// DeleteArmorPreset 删除一份预设。
func (d *DB) DeleteArmorPreset(id int64) error {
	_, err := d.Exec(`DELETE FROM armor_presets WHERE id=$1`, id)
	return err
}
