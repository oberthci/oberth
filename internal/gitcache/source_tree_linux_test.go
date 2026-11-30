package gitcache_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestAssistSourceTreeAtC(t *testing.T) {
	f := gittest.New(t)
	if err := os.Symlink("file.txt", filepath.Join(f.Work, "link")); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Work, "add", "link")
	f.Git(t, f.Work, "update-index", "--add", "--cacheinfo", "160000,"+f.Commit+",submodule")
	f.Git(t, f.Work, "commit", "-m", "Add unsupported source types")
	commit := f.Git(t, f.Work, "rev-parse", "HEAD")
	f.Git(t, f.Bare, "fetch", f.Work, "main:main")
	c := f.Cache(t, nil)
	modes, err := c.SourceTree(t.Context(), sourcecontract.Revision{Repository: gittest.Repository, Commit: commit})
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]int64{"file.txt": 0100644, "link": 0120000, "submodule": 0160000} {
		if modes[p] != want {
			t.Fatalf("C type omitted: %s=%o, want %o", p, modes[p], want)
		}
	}
}
