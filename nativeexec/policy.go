// Package nativeexec builds the native macOS child-process confinement policy.
// It does not grant the server additional privileges or alter file ownership.
package nativeexec

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed base.sbpl
var basePolicy string

//go:embed platform.sbpl
var platformPolicy string

//go:embed network.sbpl
var networkPolicy string

const SandboxExecutable = "/usr/bin/sandbox-exec"

type Policy struct {
	ReadRoots         []string `json:"read_roots"`
	ReadFiles         []string `json:"read_files"`
	WriteRoots        []string `json:"write_roots"`
	ProtectedFiles    []string `json:"protected_files"`
	ProtectedDirs     []string `json:"protected_dirs"`
	DatabaseEndpoints []string `json:"database_endpoints"`
}

// Canonical resolves existing ancestors as well as paths created after startup.
func Canonical(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
		return "", errors.New("sandbox paths must be absolute and contain no control separators")
	}
	clean := filepath.Clean(path)
	cursor := clean
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(cursor)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cursor)
		if parent == cursor {
			return "", err
		}
		tail = append(tail, filepath.Base(cursor))
		cursor = parent
	}
}
func filter(kind, path string) (string, error) {
	canonical, err := Canonical(path)
	if err != nil {
		return "", err
	}
	return "(" + kind + " " + strconv.Quote(canonical) + ")", nil
}
func (p Policy) Profile() (string, error) {
	var b strings.Builder
	b.WriteString(basePolicy)
	b.WriteString("\n")
	b.WriteString(platformPolicy)
	b.WriteString("\n")
	b.WriteString(networkPolicy)
	// Metadata is not file contents. It permits resolving the parents of an
	// explicitly granted path, without allowing reads of the rest of the home.
	b.WriteString("\n(allow file-read-metadata)\n")
	grant := func(op, kind string, paths []string) error {
		for _, path := range paths {
			f, e := filter(kind, path)
			if e != nil {
				return e
			}
			fmt.Fprintf(&b, "(%s %s %s)\n", op, kindFor(op), f)
		}
		return nil
	}
	_ = grant
	for _, path := range p.ReadRoots {
		f, e := filter("subpath", path)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&b, "(allow file-read* file-map-executable %s)\n", f)
	}
	for _, path := range p.ReadFiles {
		f, e := filter("literal", path)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&b, "(allow file-read* file-map-executable %s)\n", f)
	}
	for _, path := range p.WriteRoots {
		f, e := filter("subpath", path)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&b, "(allow file-read* file-write* file-map-executable %s)\n", f)
		literal, e := filter("literal", path)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&b, "(deny file-write-unlink (require-all %s (vnode-type DIRECTORY)))\n", literal)
	}
	// Source-side link authorization must not allow a secret inode to acquire a
	// readable name inside a workspace. File tools separately reject hard links.
	b.WriteString("(deny file-link)\n")
	for _, path := range p.ProtectedFiles {
		f, e := filter("literal", path)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&b, "(deny file-read* file-write* file-map-executable %s)\n", f)
	}
	for _, path := range p.ProtectedDirs {
		f, e := filter("subpath", path)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(&b, "(deny file-read* file-write* file-map-executable %s)\n", f)
	}
	b.WriteString("(allow network-outbound (remote ip \"*:*\"))\n(allow network-bind (local ip \"*:*\"))\n(allow network-inbound (local ip \"localhost:*\"))\n")
	for _, endpoint := range p.DatabaseEndpoints {
		if endpoint == "" || strings.ContainsAny(endpoint, "\x00\r\n\"\\") {
			return "", errors.New("invalid protected database endpoint")
		}
		fmt.Fprintf(&b, "(deny network-outbound (remote ip %s))\n", strconv.Quote(endpoint))
	}
	// Process inspection/signals are restricted to same-sandbox by basePolicy.
	// The trusted server and the file-broker parent never join this sandbox.
	return b.String(), nil
}
func kindFor(string) string { return "file-read*" }

// Wrap preserves process groups, cancellation, pipes and ExtraFiles. The MAC
// policy is imposed before any requested tool code is executed and is inherited
// by descendants, even when they change environment variables.
func (p Policy) Wrap(c *exec.Cmd) error {
	if c == nil || c.Path == "" {
		return errors.New("missing sandbox command")
	}
	profile, err := p.Profile()
	if err != nil {
		return err
	}
	if len(profile) > 96<<10 {
		return errors.New("sandbox policy exceeds the bounded command-line size")
	}
	target := c.Path
	args := append([]string(nil), c.Args...)
	if len(args) == 0 {
		args = []string{target}
	}
	c.Path = SandboxExecutable
	c.Args = append([]string{SandboxExecutable, "-p", profile, "--", target}, args[1:]...)
	return nil
}

// LimitedBuffer rejects oversized helper responses instead of silently truncating.
type LimitedBuffer struct {
	bytes.Buffer
	Limit int
}

func (b *LimitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.Limit {
		return 0, errors.New("isolated helper response exceeds limit")
	}
	return b.Buffer.Write(p)
}
