package gitcache

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestListRefsStartsGitDirectly(t *testing.T) {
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
	if err := os.Remove(filepath.Join(p, "parent.pid")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListRefs(t.Context(), repo); err != nil {
		t.Fatal(err)
	}
	parent, err := os.ReadFile(filepath.Join(p, "parent.pid"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(parent)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("ListRefs started Git through another process: parent %s, server %d", parent, os.Getpid())
	}
}
