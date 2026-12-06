package db

import "testing"

func TestArmorMigrationPreservesSavedConfiguration(t *testing.T) {
	dsn := scratchDSN(t, "armor_existing")
	d, err := openWithMigrations(dsn, findingCheckMigrationPrefix(t, "0041_"))
	if err != nil {
		t.Fatal(err)
	}
	// Old installations already have this table and settings, although the
	// replacement application had stopped exposing them.
	_, err = d.Exec(`CREATE TABLE armor_presets (
		id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL UNIQUE,
		text TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now());
		INSERT INTO armor_presets(id,name,text) VALUES(8,'老魏破甲测试预设','SYNTHETIC-旧版正文');`)
	if err != nil {
		d.Close()
		t.Fatal(err)
	}
	want := map[string]string{"armor_enabled": "true", "armor_prompt": "SYNTHETIC-旧版正文", "armor_preset_active": "8", "armor.agent.worker": "true"}
	for key, value := range want {
		if err := d.SetSetting(key, value); err != nil {
			d.Close()
			t.Fatal(err)
		}
	}
	d.Close()
	d, err = Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	preset, err := d.GetArmorPreset(8)
	if err != nil || preset.Name != "老魏破甲测试预设" || preset.Text != want["armor_prompt"] {
		t.Fatal("migration changed the saved preset", preset, err)
	}
	for key, value := range want {
		got, exists, err := d.GetSetting(key)
		if err != nil || !exists || got != value {
			t.Fatalf("migration changed %s: %q %v", key, got, err)
		}
	}
	if _, err := d.ListRefusalSamples(1); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ListGoaltextRules(); err != nil {
		t.Fatal(err)
	}
	applied := assertEmbeddedApplied(t, d)
	assertReopenIsNoop(t, dsn, applied)
}
