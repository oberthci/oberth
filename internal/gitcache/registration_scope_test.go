package gitcache_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestRegistrationEnumerationCannotMissANewStore(t *testing.T) {
	for _, scope := range []string{"", "origin", "origin/team", gittest.Repository} {
		t.Run("scope="+scope, func(t *testing.T) { registrationBeforeNewStore(t, scope) })
	}
}

func registrationBeforeNewStore(t *testing.T, scope string) {
	t.Helper()
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	var mu sync.Mutex
	address := f.Bare
	cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
		mu.Lock()
		defer mu.Unlock()
		return gitcache.Remote{URL: address, RepositoryID: 1, DefaultBranch: "refs/heads/main"}, nil
	}
	c := reviewNew(t, cfg)
	entered := make(chan struct{}, 2)
	applyA, applyB := make(chan struct{}), make(chan struct{})
	done := make(chan error, 2)
	for i, next := range []string{f.Bare + "-changed", f.Bare} {
		go func() {
			done <- c.RegistrationChange(t.Context(), scope, func() error {
				entered <- struct{}{}
				if i == 0 {
					<-applyA
				} else {
					<-applyB
				}
				mu.Lock()
				address = next
				mu.Unlock()
				return nil
			})
		}()
	}
	<-entered
	<-entered
	if err := c.Init(t.Context(), gittest.Repository); err == nil {
		t.Fatal("new store escaped in-progress registration mutations")
	}
	close(applyA)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	close(applyB)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// A new lookup after both receipts may materialize the current registration.
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
}

func TestRegistrationReceiptDefeatsAnUnfinishedLookup(t *testing.T) {
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
		if calls.Add(1) == 2 {
			close(entered)
			<-release
		}
		return gitcache.Remote{URL: f.Bare, RepositoryID: 1, DefaultBranch: "refs/heads/main"}, nil
	}
	c := reviewNew(t, cfg)
	done := make(chan error, 1)
	go func() { done <- c.Init(t.Context(), gittest.Repository) }()
	<-entered
	for range 2 {
		if err := c.RegistrationChange(t.Context(), "origin", func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	if err := <-done; err == nil {
		t.Fatal("lookup crossed registration ABA receipts")
	}
}

func TestUnrelatedRegistrationPreservesPinEvidence(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	barrier := stopEvidence(t, x.c, "ancestry")
	done := asyncPin(t, x, x.pipeline.Commit)
	barrier.wait(t)
	if err := x.c.RegistrationChange(t.Context(), "elsewhere", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	barrier.open()
	if got := <-done; got.err != nil || !got.reachable {
		t.Fatal("unrelated registration invalidated a pin", got)
	}
}
