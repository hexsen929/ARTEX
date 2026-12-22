package db

import "testing"

func TestTaskExposurePolicyInheritsGlobalAndCanRequireProxy(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	defer d.Close()
	task, err := d.CreateTask("exposure-policy-fixture", "single task proxy policy", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()
	previous, ok, err := d.GetSetting("exposure_mode")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if ok {
			_ = d.SetSetting("exposure_mode", previous)
		} else {
			_, _ = d.Exec(`DELETE FROM settings WHERE key='exposure_mode'`)
		}
	}()
	if err := d.SetSetting("exposure_mode", "prefer_proxy"); err != nil {
		t.Fatal(err)
	}
	inherited, err := d.TaskExecutionPolicy(t.Context(), task.ID)
	if err != nil || inherited.EffectiveExposureMode != "prefer_proxy" {
		t.Fatalf("inherit=%+v err=%v", inherited, err)
	}
	explicit, err := d.SetTaskExposureMode(t.Context(), task.ID, "require_proxy")
	if err != nil || explicit.ExposureMode != "require_proxy" || explicit.EffectiveExposureMode != "require_proxy" {
		t.Fatalf("explicit=%+v err=%v", explicit, err)
	}
	if _, err := d.SetTaskExposureMode(t.Context(), task.ID, "invalid"); err == nil {
		t.Fatal("invalid proxy policy accepted")
	}
}
