package main

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestComposedRegistrationFencesCachedProducerEvidence(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"repository", "upstream"} {
		t.Run(operation, func(t *testing.T) { composedEvidenceChange(t, operation) })
	}
}

func composedEvidenceChange(t *testing.T, operation string) {
	t.Helper()
	f := gittest.New(t)
	now := func() time.Time { return time.Unix(2000000000, 0) }
	db, err := openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a := stateport.Action{Actor: "operator"}
	u := stateport.Upstream{Name: "origin", Org: "team", Kind: "ssh", BaseURL: "ssh://git@forge.oberth.ci/team", KeyName: "shared"}
	if err := db.RegisterUpstream(t.Context(), a, u); err != nil {
		t.Fatal(err)
	}
	r, err := db.RegisterRepository(t.Context(), a, gittest.Repository)
	if err != nil {
		t.Fatal(err)
	}
	c := composedEvidenceCache(t, f, r.ID, now)
	at := sourcecontract.Revision{Repository: gittest.Repository, Commit: f.Commit}
	if _, reachable, err := c.Pin(t.Context(), at); err != nil || !reachable {
		t.Fatal("initial snapshot did not authorize", reachable, err)
	}
	s := serverPeopleStore{Store: db, owner: &serverOwners{cache: c}}
	if operation == "repository" {
		_, err = s.RegisterRepository(t.Context(), a, gittest.Repository)
	} else {
		err = s.RegisterUpstreamBinding(t.Context(), a, u)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, reachable, err := c.Pin(t.Context(), at); reachable || err == nil {
		t.Fatal("registration receipt left old evidence usable", reachable, err)
	}
}

func composedEvidenceCache(t *testing.T, f *gittest.Fixture, id int64, now func() time.Time) *gitcache.Cache {
	contracttest.NativeProcess(t)
	t.Helper()
	// Transport slowness answers immediately, so only the cache can decide.
	binary := filepath.Join(t.TempDir(), "git")
	body := fmt.Sprintf("#!/bin/sh\nfor a do\n if [ \"$a\" = ls-remote ]; then printf '%%s\\n' %q >&2; exit 128; fi\ndone\nexec %q \"$@\"\n", gitssh.ReasonUnanswered, f.Binary)
	if err := testwait.WriteExecutable(binary, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(f.Root, "cache"), Scratch: filepath.Join(f.Root, "scratch"), Binary: binary, Now: now,
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{URL: f.Bare, RepositoryID: id, DefaultBranch: "refs/heads/main"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	return c
}
