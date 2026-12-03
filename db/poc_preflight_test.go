package db

import (
	"context"
	"strings"
	"testing"
)

func TestKBIntentContextUsesCurrentIntentAndAnchorsWithoutAuth(t *testing.T) {
	d, prefix := pocPortDB(t)
	ctx := context.Background()
	task, err := d.CreateTask("generic fixture", "generic goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	var asset int64
	err = d.QueryRow(`INSERT INTO assets(type,domain,url,service_type,service_name,page_title,technologies,auth) VALUES('service',$1,$2,'http','http','Synthetic Product',ARRAY['LateProduct'],ARRAY[jsonb_build_object('password','hidden-auth')]) RETURNING id`, prefix+".example.test", "https://hidden-user:hidden-pass@"+prefix+".example.test/path?token=hidden-query#hidden-fragment").Scan(&asset)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(`DELETE FROM assets WHERE id=$1`, asset) })
	intent, err := d.Exploration(task.ExplorationID).AddIntent(map[string]any{"summary": "current intent anchor", "asset_ids": []int64{asset}}, 5, []int64{asset}, "planner")
	if err != nil {
		t.Fatal(err)
	}
	query, err := d.KBIntentContext(ctx, task.ID, intent)
	if err != nil || !strings.Contains(query, "current intent anchor") || !strings.Contains(query, "LateProduct") || !strings.Contains(query, prefix+".example.test") {
		t.Fatal(query, err)
	}
	for _, hidden := range []string{"hidden-auth", "hidden-user", "hidden-pass", "hidden-query", "hidden-fragment"} {
		if strings.Contains(query, hidden) {
			t.Fatalf("implicit query leaked %s: %q", hidden, query)
		}
	}
	if len([]rune(query)) > 1600 {
		t.Fatal("unbounded intent context", len(query))
	}
	other, err := d.CreateTask("unrelated fixture", "unrelated goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(other.ID) })
	if got, err := d.KBIntentContext(ctx, other.ID, intent); err != nil || got != "" {
		t.Fatalf("cross-task intent context: %q, %v", got, err)
	}
}
