package gitcache

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

// A read starts Git itself, not another copy of the server binary. Only a
// command with hooks pays for a supervisor.
func TestOnlyHookedGitHasSupervisor(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "git")
	if err := testwait.WriteExecutable(binary, []byte("#!/bin/sh\nprintf '%s\\n' \"$PPID\" > parent.pid\nexec /usr/bin/git \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := New(t.Context(), Config{Root: t.TempDir(), Scratch: t.TempDir(), Binary: binary})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	repo := "origin/team/widget"
	if err := c.Init(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	p, err := c.path(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name       string
		supervised bool
		run        func(context.Context) error
	}{
		{"list refs", false, func(ctx context.Context) error { _, err := c.ListRefs(ctx, repo); return err }},
		{"read objects", false, func(ctx context.Context) error {
			return c.batch(ctx, p, func(io.Writer, io.Reader) error { return nil })
		}},
		{"hooks", true, func(ctx context.Context) error {
			return c.run(ctx, command{dir: p, args: []string{"for-each-ref"}, hooks: true})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if supervised := gitParent(t, p, test.run) != os.Getpid(); supervised != test.supervised {
				t.Fatalf("Git started through another process: %v, want %v", supervised, test.supervised)
			}
		})
	}
}

// Returns the parent process the fixture Git recorded for one command.
func gitParent(t *testing.T, store string, run func(context.Context) error) int {
	t.Helper()
	record := filepath.Join(store, "parent.pid")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return parent
}
