package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDoctorNeverCreatesRuntimeArtifacts(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.json")
	if err := os.WriteFile(config, []byte(`{"skill_dir":"`+filepath.ToSlash(filepath.Join(root, "missing-skills"))+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_CONFIG", config)
	t.Setenv("OPENAI_TOOLS_MANIFEST", filepath.Join(root, "missing-manifest.json"))
	var out, errOut bytes.Buffer
	if code := runDoctor([]string{"-data", filepath.Join(root, "missing-data"), "-json"}, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%s output=%s", code, &errOut, &out)
	}
	var report struct {
		ReadOnly bool         `json:"read_only"`
		Items    []doctorItem `json:"items"`
	}
	if json.Unmarshal(out.Bytes(), &report) != nil || !report.ReadOnly {
		t.Fatalf("invalid report: %s", &out)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("doctor wrote artifacts: %v", entries)
	}
}
func TestDoctorRejectsTrailingArgumentsAndBadTimeout(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"-timeout", "0s"}, {"-timeout", "6m"}} {
		var out bytes.Buffer
		if code := runDoctor(args, &out, &out); code != 2 {
			t.Fatalf("args %v code %d", args, code)
		}
	}
}
func TestEarlyCLIRejectsUnknownCommandsBeforeStartup(t *testing.T) {
	for _, args := range [][]string{{"unknown"}, {"-data", "/nonexistent", "doctor"}, {"-unknown-flag"}, {"--version", "extra"}} {
		handled, code := runEarlyCommand(args)
		if !handled || code != 2 {
			t.Fatalf("%v: handled=%v code=%d", args, handled, code)
		}
	}
	if handled, _ := runEarlyCommand([]string{"-addr", "127.0.0.1:9999", "-exec-uid", "-1"}); handled {
		t.Fatal("valid ordinary arguments intercepted")
	}
}
