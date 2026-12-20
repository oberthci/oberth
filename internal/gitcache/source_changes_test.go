package gitcache_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestSourceChangesReadsTwoExactCommits(t *testing.T) {
	f := gittest.New(t)
	f.Write(t, "file.txt", []byte("modified\n"))
	f.Write(t, "nested/new", []byte{0, 1})
	fix := f.CommitFile(t, "fixture fix")
	f.Git(t, f.Work, "push", f.Bare, "HEAD:refs/heads/main")
	c := f.Cache(t, nil)
	revision := sourcecontract.Revision{Repository: gittest.Repository, Commit: f.Commit}
	paths, err := c.SourceChanges(t.Context(), revision, fix, 2)
	if err != nil || len(paths) != 2 || !paths["file.txt"] || !paths["nested/new"] {
		t.Fatal("changed Git leaves differ", paths, err)
	}
	if paths, err = c.SourceChanges(t.Context(), revision, fix, 1); err == nil || paths != nil {
		t.Fatal("tree delta exceeded its path bound", paths, err)
	}
}
