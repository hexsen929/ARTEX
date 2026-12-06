package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestManagedCleanupLargeDirectoryRetainsOwnedFiles(t *testing.T) {
	s, token, _ := pocTestServer(t)
	live, err := s.m.pg.CreateConversation("reporter", "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.m.pg.DeleteConversation(live.ID)
	root := filepath.Join(s.m.dir, "transcripts")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	// More than the former 4096-entry limit, spread across read batches. Every
	// one of these transcripts still belongs to a saved conversation.
	for i := range 4100 {
		p := filepath.Join(root, fmt.Sprintf("conv-%d.chunk%d", live.ID, i))
		if err := os.WriteFile(p, []byte("retained fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	orphans := []string{}
	for _, id := range []int{999999999, 999999997, 999999996} {
		orphan := filepath.Join(root, fmt.Sprintf("conv-%d.txt", id))
		if err := os.WriteFile(orphan, []byte("orphan fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		orphans = append(orphans, orphan)
	}
	slices.Sort(orphans)
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "conv-999999998")); err != nil {
		t.Fatal(err)
	}
	code, response := pocRequest(t, s, token, "GET", "/api/maintenance/cleanup", nil)
	if code != 200 || response["total_count"] != float64(len(orphans)) {
		t.Fatalf("large directory scan failed: %d %v", code, response)
	}
	items, next, err := s.scanOperatorCleanup(t.Context())
	if err != nil || next != response["scan_token"] {
		t.Fatalf("unchanged batched scan changed token: %v", err)
	}
	for _, item := range items {
		if item.Key == "orphan_transcripts" && !slices.Equal(item.Paths, orphans) {
			t.Fatalf("owned transcript or symlink selected: %v", item.Paths)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 4104 {
		t.Fatalf("read-only scan changed directory entries: %d %v", len(entries), err)
	}
}

func TestManagedCleanupDirectoryCancellation(t *testing.T) {
	root := t.TempDir()
	for i := range 300 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := 0
	err := cleanupReadDir(ctx, root, func(fs.DirEntry) error {
		seen++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || seen != 1 {
		t.Fatalf("canceled scan continued: visited=%d err=%v", seen, err)
	}
}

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
