package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestServerReleaseRerunOfCISuffixTagUsesFreshFacts(t *testing.T) {
	for _, version := range []string{"v6.12.111-r4", "v5.15.221-r2", "v2.0.0-rc.2"} {
		t.Run(version, func(t *testing.T) {
			checkCISuffixFreshFacts(t, version)
		})
	}
}

func checkCISuffixFreshFacts(t *testing.T, version string) {
	t.Helper()
	f := newDeliveryFixture(t)
	git := gittest.New(t)
	cache, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(git.Root, "cache"), Scratch: filepath.Join(git.Root, "scratch"), Binary: git.Binary, Now: f.o.c.clock.Now, Upstream: func(context.Context, string) (gitcache.Remote, error) {
		return gitcache.Remote{RepositoryID: f.run.RepositoryID, URL: git.Bare, DefaultBranch: "refs/heads/main"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	f.o.cache = cache
	if err := cache.Init(t.Context(), f.run.Repo); err != nil {
		t.Fatal(err)
	}
	old := acceptCISuffixRun(t, f, version, git.Commit)
	repo, err := f.o.c.store.Repository(t.Context(), old.Repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := app.Request{Repository: old.Repo, Ref: gitport.Ref{Name: old.Ref, ObjectSHA: old.ObjectSHA, CommitSHA: *old.CommitSHA}, Trigger: model.TriggerTag}
	if err := f.o.resolveRelease(t.Context(), repo, &r, old.ID); err != nil {
		t.Fatal(err)
	}
	if !r.Release || r.Original != nil || r.ReleaseHead.CommitSHA != git.Commit {
		t.Fatal("CI rerun retained build classification or facts", r)
	}
	facts, err := app.VerifiedReleaseFacts(t.Context(), r, workflowpolicy.ReleaseFile, f.o.c.store)
	if err != nil || facts.Version != version || facts.BuildStatus != "passed" {
		t.Fatal("fresh release facts refused", facts, err)
	}
}
