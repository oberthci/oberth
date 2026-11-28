package gitcache_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestFirstCloneCannotCrossRegistrationABA(t *testing.T) {
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	var mu sync.Mutex
	url := f.Bare
	cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
		mu.Lock()
		defer mu.Unlock()
		return gitcache.Remote{URL: url, RepositoryID: 1, DefaultBranch: "refs/heads/main"}, nil
	}
	c := reviewNew(t, cfg)
	barrier := stopEvidence(t, c, "clone snapshot")
	done := make(chan error, 1)
	go func() { done <- c.Init(t.Context(), gittest.Repository) }()
	barrier.wait(t)
	for _, next := range []string{f.Bare + "-moved", f.Bare} {
		if err := c.RegistrationChange(t.Context(), gittest.Repository, func() error {
			mu.Lock()
			defer mu.Unlock()
			url = next
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	barrier.open()
	if err := <-done; err == nil {
		t.Fatal("first clone crossed a registration ABA barrier")
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "origin", "team", "widget.git", "HEAD")); !os.IsNotExist(err) {
		t.Fatal("obsolete clone was published", err)
	}
}
