//go:build linux

package gitcache

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

type ancestryIdentityFixture struct {
	cache                          *Cache
	root, first, next, blob, calls string
}

func newAncestryIdentityFixture(t *testing.T) ancestryIdentityFixture {
	t.Helper()
	binary := os.Getenv("OBERTH_TEST_GIT")
	if binary == "" {
		var err error
		binary, err = exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	git := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), binary, args...)
		cmd.Dir, cmd.Stdin = root, strings.NewReader(input)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("", "init", "--bare")
	tree := git("", "mktree")
	first := git("first", "commit-tree", tree)
	next := git("next", "commit-tree", tree, "-p", first)
	blob := git("blob", "hash-object", "-w", "--stdin")
	log := filepath.Join(root, "ancestry-calls")
	wrapper := filepath.Join(root, "git-wrapper")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	body := "#!/bin/sh\nfor arg do\n if [ \"$arg\" = merge-base ]; then echo called >> " + quote(log) + "; fi\ndone\nexec " + quote(binary) + " \"$@\"\n"
	if err := testwait.WriteExecutable(wrapper, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	return ancestryIdentityFixture{cache: &Cache{config: Config{Root: root, Binary: wrapper}, budgets: defaultGitBudgets()},
		root: root, first: first, next: next, blob: blob, calls: log}
}

func TestIdenticalHeadUsesVerifiedCommitWithoutAncestryProcess(t *testing.T) {
	x := newAncestryIdentityFixture(t)
	if ok, err := x.cache.reaches(t.Context(), x.root, x.first, x.first); err != nil || !ok {
		t.Fatal("verified identical commit refused", ok, err)
	}
	if _, err := os.Stat(x.calls); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("identical head launched a redundant ancestry process", err)
	}
	if ok, err := x.cache.reaches(t.Context(), x.root, x.first, x.next); err != nil || !ok {
		t.Fatal("distinct descendant refused", ok, err)
	}
	if data, err := os.ReadFile(x.calls); err != nil || string(data) != "called\n" {
		t.Fatal("distinct head skipped native ancestry", string(data), err)
	}
	if ok, err := x.cache.reaches(t.Context(), x.root, x.next, x.first); err != nil || ok {
		t.Fatal("non-ancestor admitted", ok, err)
	}
}

func TestIdenticalHeadStillVerifiesObjectsAndContext(t *testing.T) {
	x := newAncestryIdentityFixture(t)
	missing := strings.Repeat("f", 40)
	if ok, err := x.cache.reaches(t.Context(), x.root, missing, missing); err != nil || ok {
		t.Fatal("identical missing object admitted", ok, err)
	}
	if ok, err := x.cache.reaches(t.Context(), x.root, x.blob, x.blob); err == nil || ok {
		t.Fatal("identical blob admitted", ok, err)
	}
	cause := errors.New("caller stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	if ok, err := x.cache.reaches(ctx, x.root, x.first, x.first); !errors.Is(err, cause) || ok {
		t.Fatal("canceled identical head admitted", ok, err)
	}
	x.cache.config.Binary = filepath.Join(x.root, "missing-git")
	if ok, err := x.cache.reaches(t.Context(), x.root, x.first, x.first); err == nil || ok {
		t.Fatal("failed commit verification admitted", ok, err)
	}
}
