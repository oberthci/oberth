//go:build linux

package gitcache_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestSnapshotInvalidationDoesNotCreateAnEmptyRecord(t *testing.T) {
	f := gittest.New(t)
	now := time.Unix(2000000000, 0)
	cfg := reviewConfig(t, f)
	cfg.Now = func() time.Time { return now }
	c := reviewNew(t, cfg)
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	stamp := filepath.Join(f.Store(), "oberth-refreshed")
	if data, err := os.ReadFile(stamp); err != nil || len(data) == 0 {
		t.Fatal("initial trusted record absent", err)
	}
	f.Git(t, f.Work, "push", f.Bare, "HEAD:refs/heads/nightly")
	now = now.Add(time.Minute)
	seen := false
	gitcache.EvidenceBarrier(c, func(phase string) {
		if phase == "snapshot publication" {
			seen = true
			if _, err := os.Lstat(stamp); !os.IsNotExist(err) {
				t.Error("snapshot invalidation created a redundant empty record", err)
			}
		}
	})
	if err := c.Fetch(t.Context(), gittest.Repository); err != nil || !seen {
		t.Fatal("snapshot did not reach publication", err, seen)
	}
	if data, err := os.ReadFile(stamp); err != nil || len(data) == 0 {
		t.Fatal("completed snapshot did not publish its trusted record", err)
	}
}
