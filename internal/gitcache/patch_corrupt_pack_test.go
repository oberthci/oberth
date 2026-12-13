package gitcache_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
)

func TestSavedPatchCorruptPackStopsBeforeDeletingRefs(t *testing.T) {
	for _, ended := range []bool{false, true} {
		name := "active"
		if ended {
			name = "ended"
		}
		t.Run(name, func(t *testing.T) {
			checkSavedPatchCorruptPack(t, ended)
		})
	}
}

func checkSavedPatchCorruptPack(t *testing.T, ended bool) {
	t.Helper()
	f := gittest.New(t)
	owner := gitcache.Owner{ID: "owner", Bindings: f.Bindings(f.Commit)}
	if ended {
		owner.PatchUntil = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	}
	c := f.Cache(t, func(context.Context, string) (gitcache.OwnerPage, error) {
		return gitcache.OwnerPage{Owners: []gitcache.Owner{owner}}, nil
	})
	if err := c.Keep(t.Context(), "orphan", owner.Bindings); err != nil {
		t.Fatal(err)
	}
	damagePatchSourcePack(t, f)
	assertCorruptPackStopsCollection(t, c, f, owner)
}

func damagePatchSourcePack(t *testing.T, f *gittest.Fixture) {
	t.Helper()
	f.Git(t, f.Store(), "gc", "--prune=now")
	packs, err := filepath.Glob(filepath.Join(f.Store(), "objects", "pack", "*.pack"))
	if err != nil || len(packs) != 1 {
		t.Fatal("expected one packed source", packs, err)
	}
	pack, err := os.ReadFile(packs[0])
	if err != nil {
		t.Fatal(err)
	}
	copy(pack[:4], "NOPE")
	if err := os.Chmod(packs[0], 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(packs[0], pack, 0600); err != nil {
		t.Fatal(err)
	}
}

func assertCorruptPackStopsCollection(t *testing.T, c *gitcache.Cache, f *gittest.Fixture, owner gitcache.Owner) {
	t.Helper()
	_, err := c.SourceTree(t.Context(), owner.Bindings[0].Revision)
	var unavailable *gitport.UnavailableError
	if !errors.As(err, &unavailable) {
		t.Errorf("damaged source must be unavailable, got %T: %v", err, err)
	}
	if err := c.GC(t.Context()); !errors.As(err, &unavailable) {
		t.Errorf("damaged repository must stop cleanup as unavailable: %v", err)
	}
	refs := f.Git(t, f.Store(), "for-each-ref", "--format=%(refname)", "refs/oberth/keep/")
	if !strings.Contains(refs, "/orphan/") {
		t.Error("cleanup deleted refs after a damaged pack was mistaken for a missing commit")
	}
}
