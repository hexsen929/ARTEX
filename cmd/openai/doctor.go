package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hexsen929/openai/config"
	"github.com/hexsen929/openai/server"
	"github.com/hexsen929/openai/tools"
)

// runEarlyCommand dispatches before bootstrap can replace files or touch keys.
// Go flags stop at the first positional token: reject it before normal startup.
func runEarlyCommand(args []string) (bool, int) {
	if len(args) > 0 && args[0] == "doctor" {
		return true, runDoctor(args[1:], os.Stdout, os.Stderr)
	}
	if len(args) > 0 && args[0] == "--version" {
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "--version does not take arguments")
			return true, 2
		}
		fmt.Fprintln(os.Stdout, version)
		return true, 0
	}
	// Validate argument shape without reading config or changing process state.
	fs := flag.NewFlagSet("openai", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.String("addr", "127.0.0.1:8787", "HTTP listen address")
	fs.String("data", "", "runtime data directory")
	fs.String("proxy", "", "traffic recording proxy address")
	fs.Int("exec-uid", server.DefaultExecUID, "agent executor uid")
	fs.Int("exec-gid", server.DefaultExecGID, "agent executor gid")
	fs.Bool("shared-browser", false, "enable shared Chromium")
	fs.Duration("shared-browser-lock-timeout", server.DefaultSharedBrowserLockTimeout, "shared browser idle lock timeout")
	fs.Bool(server.DevNoIsolationFlag, false, "DEVELOPMENT ONLY: bypass failed isolation self-test")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, 0
		}
		return true, 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected positional arguments; use openai doctor or -help")
		return true, 2
	}
	return false, 0
}

type doctorItem struct {
	Severity string `json:"severity"`
	Name     string `json:"name"`
	Note     string `json:"note"`
}

// runDoctor only reads metadata/hashes. Database probing is explicit and uses a
// read-only transaction; it never calls db.Open or config.SkillDir (both write).
func runDoctor(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(errOut)
	data := fs.String("data", filepath.Join(config.BaseDir(), "data"), "runtime data directory")
	database := fs.Bool("database", false, "also connect to PostgreSQL in a read-only transaction (no migrations)")
	asJSON := fs.Bool("json", false, "print structured results")
	timeout := fs.Duration("timeout", 20*time.Second, "maximum inventory and optional database check duration")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || *timeout <= 0 || *timeout > 5*time.Minute {
		fmt.Fprintln(errOut, "doctor expects flags only and timeout in (0,5m]")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	items := []doctorItem{}
	add := func(severity, name, note string) { items = append(items, doctorItem{severity, name, note}) }
	cfg, err := config.Load()
	if err != nil {
		add("FAIL", "configuration", "configuration file cannot be read or parsed")
	} else {
		add("OK", "configuration", config.Path())
	}
	if st, e := os.Stat(*data); os.IsNotExist(e) {
		add("WARN", "data", "directory is not present; no directory was created")
	} else if e != nil || !st.IsDir() {
		add("FAIL", "data", "path is not an accessible directory")
	} else {
		add("OK", "data", *data+" (metadata only; write permission not probed)")
	}
	skill := strings.TrimSpace(os.Getenv("OPENAI_SKILL_DIR"))
	if skill == "" {
		skill = cfg.SkillDir
	}
	if skill == "" {
		skill = filepath.Join(config.BaseDir(), "skills")
	}
	if st, e := os.Stat(skill); e != nil || !st.IsDir() {
		add("WARN", "skills", "skill directory is not accessible")
	} else {
		add("OK", "skills", skill)
	}
	path := tools.ManifestPathForData(*data)
	manifest, e := tools.Load(path)
	if os.IsNotExist(e) {
		add("WARN", "tool manifest", "manifest not installed: "+path)
	} else if e != nil {
		add("FAIL", "tool manifest", e.Error())
	} else {
		add("OK", "tool manifest", path)
		for _, r := range tools.CheckContext(ctx, manifest, *data) {
			sev, note := "OK", "sha256 matches"
			switch r.Status {
			case tools.StatusUnpinned:
				sev, note = "WARN", "present; integrity is not pinned"
			case tools.StatusMissing:
				sev, note = "WARN", "optional tool is missing or unreadable"
			case tools.StatusMismatch:
				sev, note = "FAIL", "sha256 mismatch"
			}
			if r.HostIncompatible {
				sev = "FAIL"
			}
			if r.PlatformWarning != "" {
				note += "; " + r.PlatformWarning
				if sev == "OK" {
					sev = "WARN"
				}
			}
			if r.ResolvedWarning != "" {
				note += "; " + r.ResolvedWarning
				if sev == "OK" {
					sev = "WARN"
				}
			}
			add(sev, "tool "+r.Entry.Name, note)
		}
	}
	if *database {
		dsn, source, e := config.PostgresDSN()
		if e != nil {
			add("FAIL", "database", "PostgreSQL is not configured")
		} else {
			d, e := sql.Open("pgx", dsn)
			if e == nil {
				defer d.Close()
				d.SetMaxOpenConns(1)
				var tx *sql.Tx
				tx, e = d.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
				if e == nil {
					var n int
					e = tx.QueryRowContext(ctx, "SELECT 1").Scan(&n)
					_ = tx.Rollback()
				}
			}
			if e != nil {
				add("FAIL", "database", "read-only probe failed ("+source+")")
			} else {
				add("OK", "database", "read-only probe succeeded ("+source+")")
			}
		}
	} else {
		add("SKIP", "database", "not contacted; use -database for a read-only connection probe")
	}
	if ctx.Err() != nil {
		add("FAIL", "deadline", "inspection stopped at its time limit")
	}
	exit := 0
	for _, item := range items {
		if item.Severity == "FAIL" {
			exit = 1
		}
	}
	if *asJSON {
		if json.NewEncoder(out).Encode(map[string]any{"read_only": true, "items": items, "ok": exit == 0}) != nil {
			return 1
		}
	} else {
		fmt.Fprintln(out, "OpenAI doctor — read-only inspection; no service or tool is started")
		for _, item := range items {
			fmt.Fprintf(out, "[%s] %s: %s\n", item.Severity, item.Name, item.Note)
		}
	}
	return exit
}
