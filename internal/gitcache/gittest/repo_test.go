package gittest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepositoryFixtureCopiesAreIndependent(t *testing.T) {
	t.Parallel()
	first, second := New(t), New(t)
	first.Write(t, "file.txt", []byte("first copy only\n"))
	first.CommitFile(t, "first copy only")
	first.Git(t, first.Bare, "update-ref", "-d", "refs/heads/main")

	for _, repo := range []*Fixture{second, New(t)} {
		if got := repo.Git(t, repo.Bare, "remote", "get-url", "origin"); got != repo.Work {
			t.Fatalf("copied remote uses %q, want %q", got, repo.Work)
		}
		if got := repo.Git(t, repo.Bare, "rev-parse", "refs/heads/main"); got != repo.Commit {
			t.Fatal("another copy changed the initial bare ref", got)
		}
		if got := repo.Git(t, repo.Work, "status", "--porcelain"); got != "" {
			t.Fatal("another copy changed the worktree", got)
		}
		body, err := os.ReadFile(filepath.Join(repo.Work, "file.txt"))
		if err != nil || string(body) != "exact source\n" {
			t.Fatalf("another copy changed the source: %q, %v", body, err)
		}
	}

	object := filepath.Join("objects", first.Commit[:2], first.Commit[2:])
	a, err := os.Stat(filepath.Join(first.Bare, object))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat(filepath.Join(second.Bare, object))
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(a, b) {
		t.Fatal("copies share an object inode")
	}
}
