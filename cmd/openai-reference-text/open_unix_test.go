//go:build unix

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReferenceTextRejectsFIFOAndDevice(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "input.txt")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{pipe, "/dev/null"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{path}, &stdout, &stderr); code != 1 || stdout.Len() != 0 {
			t.Fatalf("path=%q code=%d stdout=%q", path, code, stdout.String())
		}
	}
}

func TestReferenceTextSafeOpenerRejectsSymlinkAndDoesNotWaitForFIFO(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openInput(link); err == nil {
		f.Close()
		t.Fatal("safe opener followed a symlink")
	}
	pipe := filepath.Join(dir, "pipe.txt")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openInput(pipe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Mode().IsRegular() {
		t.Fatalf("substituted FIFO must be rejected by descriptor check: info=%v err=%v", info, err)
	}
}
