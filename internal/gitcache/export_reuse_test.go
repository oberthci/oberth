package gitcache_test

import (
	"io"
	"k8s.io/utils/clock"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestStepLoadsReuseStagedArchive(t *testing.T) {
	f := gittest.New(t)
	c := f.Cache(t, nil)
	if repository := os.Getenv("PERF_SOURCE_REPO"); repository != "" {
		f.Git(t, f.Store(), "fetch", "--no-tags", repository, "main:refs/heads/history")
		f.Commit = f.Git(t, f.Store(), "rev-parse", "refs/heads/history")
	}
	start := (clock.RealClock{}).Now()
	first, err := c.Stage(t.Context(), f.Binding())
	if err != nil {
		t.Fatal(err)
	}
	firstTime := (clock.RealClock{}).Since(start)
	info, err := first.Body.(interface{ Stat() (os.FileInfo, error) }).Stat()
	path := first.Body.(interface{ Name() string }).Name()
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Body.Close(); err != nil {
		t.Fatal(err)
	}
	start = (clock.RealClock{}).Now()
	second, err := c.Stage(t.Context(), f.Binding())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Body.Close() }()
	secondTime := (clock.RealClock{}).Since(start)
	next, err := second.Body.(interface{ Stat() (os.FileInfo, error) }).Stat()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first stage %v; repeated stage %v", firstTime, secondTime)
	if !os.SameFile(info, next) || second.Body.(interface{ Name() string }).Name() != path {
		t.Fatal("another step rebuilt the staged archive")
	}
	if n, err := io.Copy(io.Discard, second.Body); err != nil || n != info.Size() {
		t.Fatalf("reused archive: %d %v", n, err)
	}
}

func closeExportCache(t *testing.T, c *gitcache.Cache) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveReuseInvalidatesChangedCommitTreeAndPipeline(t *testing.T) {
	t.Parallel()
	f := gittest.New(t)
	c := f.Cache(t, nil)
	original := f.Commit
	f.Git(t, f.Work, "commit", "--allow-empty", "-m", "same tree, new commit")
	sameTree := f.Git(t, f.Work, "rev-parse", "HEAD")
	if f.Git(t, f.Work, "rev-parse", original+"^{tree}") != f.Git(t, f.Work, "rev-parse", sameTree+"^{tree}") {
		t.Fatal("fixture changed the tree")
	}
	f.Write(t, "file.txt", []byte("changed source\n"))
	changedTree := f.CommitFile(t, "changed tree")
	f.Write(t, ".oberth/build.yaml", []byte("changed pipeline\n"))
	changedPipeline := f.CommitFile(t, "changed pipeline")
	f.Git(t, f.Store(), "fetch", f.Work, changedPipeline)
	paths := map[string]bool{}
	for _, binding := range f.Bindings(original, sameTree, changedTree, changedPipeline) {
		stage, err := c.Stage(t.Context(), binding)
		if err != nil {
			t.Fatal(err)
		}
		path := stage.Body.(interface{ Name() string }).Name()
		if paths[path] {
			t.Fatal("changed input reused an archive", binding.Revision.Commit)
		}
		paths[path] = true
		if err := stage.Body.Close(); err != nil {
			t.Fatal(err)
		}
		again, err := c.Stage(t.Context(), binding)
		if err != nil {
			t.Fatal(err)
		}
		if again.Body.(interface{ Name() string }).Name() != path {
			t.Fatal("identical binding missed the archive")
		}
		if err := again.Body.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
