package db

import (
	"io/fs"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLegacyCutoverPreservesExtensionDataAndAddsNativeColumns(t *testing.T) {
	u, err := url.Parse(testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	u.Path += "_legacy_cutover"
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationsFS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() >= "0032_" {
			continue
		}
		data, err := fs.ReadFile(migrationsFS(), entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		before[entry.Name()] = &fstest.MapFile{Data: data}
	}
	d, err := openWithMigrations(u.String(), before)
	if err != nil {
		SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() {
		if d != nil {
			d.Close()
		}
	})
	// Public synthetic fixture for the deployed legacy column shapes. Keep a
	// real weekly rule, template body and running review through the conversion.
	_, err = d.Exec(`
ALTER TABLE task_schedules DROP CONSTRAINT IF EXISTS task_schedules_weekdays_check;
ALTER TABLE task_schedules ALTER COLUMN weekdays DROP DEFAULT;
ALTER TABLE task_schedules ALTER COLUMN weekdays TYPE TEXT USING weekdays::text;
ALTER TABLE task_schedules ALTER COLUMN weekdays SET DEFAULT '';
ALTER TABLE task_schedules DROP COLUMN version;
ALTER TABLE task_schedules ADD CONSTRAINT task_schedules_check1 CHECK(schedule_type='once' OR weekdays<>'');
ALTER TABLE report_templates DROP COLUMN updated_at;
ALTER TABLE finding_case_review_runs DROP COLUMN source_fingerprints;
ALTER TABLE finding_case_review_runs DROP COLUMN created_at;
ALTER TABLE finding_case_review_runs DROP COLUMN updated_at;`)
	if err != nil {
		t.Fatal(err)
	}
	var scheduleID, templateID, taskID, conversationID int64
	if err = d.QueryRow(`INSERT INTO task_schedules(name,schedule_type,weekdays,start_time) VALUES('legacy rule','weekly','[1, 3, 5]','09:00') RETURNING id`).Scan(&scheduleID); err != nil {
		t.Fatal(err)
	}
	if err = d.QueryRow(`INSERT INTO report_templates(body) VALUES('{"title":"legacy template","body":"keep exact content"}') RETURNING id`).Scan(&templateID); err != nil {
		t.Fatal(err)
	}
	if err = d.QueryRow(`INSERT INTO tasks(name,goal) VALUES('legacy task','synthetic upgrade fixture') RETURNING id`).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	if err = d.QueryRow(`INSERT INTO conversations(agent_key,title) VALUES('pentest','legacy review') RETURNING id`).Scan(&conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`INSERT INTO finding_case_review_runs(conversation_id,task_id,state,finding_ids,reviewed_ids) VALUES($1,$2,'running','[101,102]','[101]')`, conversationID, taskID); err != nil {
		t.Fatal(err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(u.String())
	if err != nil {
		t.Fatal(err)
	}
	var raw, days, body, state, legacyState, fingerprints, reviewError string
	var version int64
	if err = d.QueryRow(`SELECT legacy_weekdays_text,weekdays::text,version FROM task_schedules WHERE id=$1`, scheduleID).Scan(&raw, &days, &version); err != nil || raw != "[1, 3, 5]" || days != "[1, 3, 5]" || version != 1 {
		t.Fatalf("calendar content changed: raw=%q days=%q version=%d err=%v", raw, days, version, err)
	}
	if err = d.QueryRow(`SELECT body->>'body' FROM report_templates WHERE id=$1 AND updated_at IS NOT NULL`, templateID).Scan(&body); err != nil || body != "keep exact content" {
		t.Fatalf("template content changed: %q %v", body, err)
	}
	if err = d.QueryRow(`SELECT state,legacy_state,source_fingerprints::text,error FROM finding_case_review_runs WHERE conversation_id=$1 AND finding_ids='[101,102]'::jsonb AND reviewed_ids='[101]'::jsonb AND created_at IS NOT NULL AND updated_at IS NOT NULL`, conversationID).Scan(&state, &legacyState, &fingerprints, &reviewError); err != nil || state != "stopped" || legacyState != "running" || fingerprints != "{}" || !strings.Contains(reviewError, "restart review") {
		t.Fatalf("legacy review lost or silently accepted: %q %q %q %v", state, legacyState, fingerprints, err)
	}
	// The new API can still create native JSON weekdays after the upgrade.
	if _, err = d.Exec(`INSERT INTO task_schedules(name,schedule_type,weekdays,start_time) VALUES('native rule','weekly','[2,4]'::jsonb,'10:00')`); err != nil {
		t.Fatal(err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(u.String())
	if err != nil {
		t.Fatalf("idempotent reopen failed: %v", err)
	}
}
