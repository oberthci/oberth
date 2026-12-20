package main

import (
	"context"
	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestComposedPinsResolveRegistrationOnce(t *testing.T) {
	contracttest.NativeProcess(t)
	f := gittest.New(t)
	var clock atomic.Int64
	clock.Store(2000000000000000000)
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	dbpath := filepath.Join(t.TempDir(), "state.db")
	db, err := openDefaultFixtureStore(t, dbpath, store.DefaultOptions(now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	action := stateport.Action{Actor: "operator"}
	u := stateport.Upstream{Name: "origin", Org: "team", Kind: "ssh", BaseURL: "ssh://git@forge.oberth.ci/team", KeyName: "shared"}
	if err := db.RegisterUpstream(t.Context(), action, u); err != nil {
		t.Fatal(err)
	}
	r, err := db.RegisterRepository(t.Context(), action, gittest.Repository)
	if err != nil {
		t.Fatal(err)
	}
	forgeKey, _ := composeSSHKey(t, t.TempDir(), "forge-key")
	owner := &serverOwners{c: &composition{store: db, config: serverConfig{DatabaseFile: dbpath, Files: serverFiles{ForgeKey: forgeKey}}}, settings: serverRuntime{DefaultBranch: "refs/heads/main"}}
	var calls atomic.Int64
	c, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(f.Root, "cache"), Scratch: filepath.Join(f.Root, "scratch"), Binary: f.Binary, Now: now,
		Upstream: func(ctx context.Context, repo string) (gitcache.Remote, error) {
			remote, err := owner.upstream(ctx, repo)
			calls.Add(1)
			remote.URL = f.Bare
			return remote, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	calls.Store(0)
	clock.Add(int64(15*time.Minute + time.Second))
	var workers sync.WaitGroup
	for range 100 {
		workers.Go(func() {
			id, reachable, err := c.Pin(t.Context(), sourcecontract.Revision{Repository: gittest.Repository, Commit: f.Commit})
			if id != r.ID || !reachable || err != nil {
				t.Errorf("Pin: id=%v reachable=%v error=%v", id, reachable, err)
			}
		})
	}
	workers.Wait()
	if calls.Load() != 100 {
		t.Fatal("Pins repeated registration/transport setup", calls.Load())
	}
}

func TestUnchangedTransportConfigurationKeepsItsFile(t *testing.T) {
	owner := &serverOwners{c: &composition{config: serverConfig{DatabaseFile: filepath.Join(t.TempDir(), "state.db")}}}
	a := serverAdministration{owner}
	u := stateport.Upstream{Name: "origin", BaseURL: "ssh://git@forge.oberth.ci/team", KeyName: "shared"}
	p, err := a.configure(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.configure(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(p)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("unchanged transport configuration was replaced", err)
	}
	u.BaseURL = "ssh://git@changed.oberth.ci/team"
	if _, err := a.configure(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	after, err = os.Stat(p)
	if err != nil || os.SameFile(before, after) {
		t.Fatal("changed transport configuration was not replaced", err)
	}
}
