package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestManagedCleanupOwnershipSymlinksAndSnapshotChanges(t *testing.T) {
	s, _, _ := pocTestServer(t)
	live, err := s.m.pg.CreateConversation("reporter", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteConversation(live.ID)
	path := filepath.Join(s.m.dir, "sessions", "conv-999999999")
	livePath := filepath.Join(s.m.dir, "sessions", s.convBusyKey(live.ID))
	for _, p := range []string{path, livePath} {
		if err = os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(p, "saved.txt"), []byte("synthetic content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(s.m.dir, "sessions", "conv-999999998")); err != nil {
		t.Fatal(err)
	}
	items, token, err := s.scanOperatorCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range items {
		for _, p := range item.Paths {
			if p == livePath {
				t.Fatal("live conversation selected")
			}
			if p == path {
				found = true
			}
			if filepath.Base(p) == "conv-999999998" {
				t.Fatal("symlink selected")
			}
		}
	}
	if !found || token == "" {
		t.Fatal("managed orphan not found")
	}
	if err = os.WriteFile(filepath.Join(path, "saved.txt"), []byte("changed synthetic content"), 0600); err != nil {
		t.Fatal(err)
	}
	_, next, err := s.scanOperatorCleanup(t.Context())
	if err != nil || next == token {
		t.Fatal("changed scan token not invalidated", err)
	}
	if cleanupPathSafe(s.m.dir, outside) {
		t.Fatal("outside directory considered safe")
	}
}

func TestManagedCleanupOpenFileRejectionAndExplicitDeletion(t *testing.T) {
	s, token, _ := pocTestServer(t)
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Fatal("cloud cleanup verification requires lsof")
	}
	path := filepath.Join(s.m.dir, "sessions", "conv-999999997")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(path, "open-fixture.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	_, scan, err := s.scanOperatorCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w := reportPortRequest(t, s, token, "POST", "/api/maintenance/cleanup", map[string]any{"keys": []string{"orphan_sessions"}, "scan_token": scan})
	if w.Code != 409 {
		t.Fatal("open file was not protected", w.Code, w.Body.String())
	}
	file.Close()
	w = reportPortRequest(t, s, token, "POST", "/api/maintenance/cleanup", map[string]any{"keys": []string{"orphan_sessions"}, "scan_token": "old token"})
	if w.Code != 409 {
		t.Fatal("stale cleanup scan accepted", w.Code)
	}
	_, scan, err = s.scanOperatorCleanup(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w = reportPortRequest(t, s, token, "POST", "/api/maintenance/cleanup", map[string]any{"keys": []string{"orphan_sessions"}, "scan_token": scan})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("explicit orphan cleanup not applied", err)
	}
}
