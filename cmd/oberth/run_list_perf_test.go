package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepoListColdMirrorDoesNotContactForge(t *testing.T) {
	a, one, _ := repositoryKeyFixture(t)
	o := a.owner
	now := func() time.Time { return time.Unix(2000000000, 0) }
	cert, key := authority(t, now())
	o.c.identity = &serverIdentity{certBytes: cert, keyBytes: key}
	o.c.clock.Now = now
	o.c.config.Protocol = stateport.DefaultProtocol()
	o.c.config.Public.URL = "https://oberth.ci"
	forge := gittest.New(t)
	var allowClone atomic.Bool
	var calls atomic.Int64
	cache, err := gitcache.New(t.Context(), gitcache.Config{
		Root: filepath.Join(t.TempDir(), "cache"), Scratch: filepath.Join(t.TempDir(), "scratch"), Now: now, Binary: forge.Binary,
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			calls.Add(1)
			if allowClone.Load() {
				return gitcache.Remote{RepositoryID: one.ID, URL: forge.Bare, DefaultBranch: "refs/heads/main"}, nil
			}
			return gitcache.Remote{}, fmt.Errorf("list must not initialize a mirror from the forge")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	o.cache = cache
	if err := o.c.store.RegisterKey(t.Context(), stateport.Action{Actor: "operator"}, stateport.Key{Identity: "reader", Fingerprint: "reader", Kind: "agent", ParkOnPush: true, Scope: []string{"origin"}}); err != nil {
		t.Fatal(err)
	}
	part, err := o.servicePart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = part.Close(context.Background()) })
	who := apicontract.Caller{Actor: actor.Actor{Identity: "reader", Fingerprint: "reader", AuthMethod: "key", Scope: []string{"origin"}}}
	call, err := o.service.PrepareRepoList(t.Context(), who, apicontract.RepoListArgs{Repo: one.Canonical})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Repositories) != 1 {
		t.Fatal(page, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("cold repo list contacted forge %d times", calls.Load())
	}
	if r := page.Repositories[0]; r.DefaultBranch != "refs/heads/main" || r.BranchCount != nil {
		t.Fatal("cold mirror must retain configured branch and unknown count", r)
	}

	checkWarmRepoList(t, call, &calls, func() error {
		allowClone.Store(true)
		return cache.Init(t.Context(), one.Canonical)
	})
}

func checkWarmRepoList(t *testing.T, call apicontract.Call[apicontract.RepoPage], calls *atomic.Int64, initialize func() error) {
	t.Helper()

	if err := initialize(); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	page, err := call(t.Context())
	if err != nil || len(page.Repositories) != 1 {
		t.Fatal(page, err)
	}
	if calls.Load() != before {
		t.Fatal("warm list contacted forge", calls.Load()-before)
	}
	if count := page.Repositories[0].BranchCount; count == nil || *count != 1 {
		t.Fatal("warm list lost mirror branch count", page)
	}
}
