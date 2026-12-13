package gitcache_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestRepositoryRetentionNamesFinalBlocker(t *testing.T) {
	for _, operation := range []string{"archive", "remove"} {
		for _, live := range []bool{false, true} {
			name := operation + "/patches"
			if live {
				name = operation + "/live"
			}
			t.Run(name, func(t *testing.T) {
				assertRepositoryRetentionFinalBlocker(t, operation, live)
			})
		}
	}
}

func assertRepositoryRetentionFinalBlocker(t *testing.T, operation string, live bool) {
	t.Helper()
	f := gittest.New(t)
	early := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	owners := []gitcache.Owner{
		{ID: "a-early", Bindings: f.Bindings(f.Commit), PatchUntil: early},
		{ID: "m-late", Bindings: f.Bindings(f.Commit), PatchUntil: late},
		{ID: "z-middle", Bindings: f.Bindings(f.Commit), PatchUntil: early.Add(30 * time.Minute)},
	}
	if live {
		owners[1].PatchUntil = time.Time{}
	}
	c := f.Cache(t, func(context.Context, string) (gitcache.OwnerPage, error) {
		return gitcache.OwnerPage{Owners: owners}, nil
	})
	var err error
	if operation == "remove" {
		err = c.Remove(t.Context(), gittest.Repository)
	} else {
		body, e := c.Archive(t.Context(), gittest.Repository)
		err = e
		if body != nil {
			_ = body.Close()
		}
	}
	var retained *gitcache.RetainedError
	if !errors.As(err, &retained) {
		t.Fatal("retention was not refused", err)
	}
	if retained.Owner != "m-late" || !retained.PatchUntil.Equal(owners[1].PatchUntil) {
		t.Fatalf("advice names an earlier blocker: %v; want owner m-late, until %s", err, owners[1].PatchUntil)
	}
}
