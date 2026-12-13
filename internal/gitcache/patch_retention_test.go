package gitcache_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestSavedPatchCollectionPreservesPresentRootsBesideGoneRoots(t *testing.T) {
	f := gittest.New(t)
	bindings := f.Bindings(strings.Repeat("a", 40), f.Commit)
	until := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	c := f.Cache(t, func(context.Context, string) (gitcache.OwnerPage, error) {
		return gitcache.OwnerPage{Owners: []gitcache.Owner{{ID: "ended", Bindings: bindings, PatchUntil: until}}}, nil
	})
	f.Git(t, f.Store(), "update-ref", "-d", "refs/heads/main")
	f.Git(t, f.Store(), "update-ref", "-d", "refs/oberth/upstream/heads/main")
	if err := c.GC(t.Context()); err != nil {
		t.Fatal("gone root blocked collection", err)
	}
	if _, err := c.SourceTree(t.Context(), bindings[1].Revision); err != nil {
		t.Fatal("existing root was not protected", err)
	}
	if refs := f.Git(t, f.Store(), "for-each-ref", "--format=%(refname)", "refs/oberth/keep/"); refs != "refs/oberth/keep/ended/"+f.Commit {
		t.Fatal("collection did not retain exactly the existing root", refs)
	}
}
