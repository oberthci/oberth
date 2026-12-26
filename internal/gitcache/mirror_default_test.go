package gitcache_test

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestRefreshAdvancesAcceptedDefaultOnlyWhenForgeContainsIt(t *testing.T) {
	for _, mode := range []string{"fast-forward", "already tracked", "diverged", "forge behind", "missing default"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkAcceptedDefaultRefresh(t, mode)
		})
	}
}

func checkAcceptedDefaultRefresh(t *testing.T, mode string) {
	t.Helper()
	const branch = "refs/heads/main"
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	var changes []gitcache.RefUpdate
	cfg.RefChanged = func(_ context.Context, _ string, updates []gitcache.RefUpdate) {
		for _, update := range updates {
			if update.Ref == branch {
				changes = append(changes, update)
			}
		}
	}
	cfg.PreReceive = func(ctx context.Context, e gitcache.ReceiveEvent, source *gitcache.ReceiveSource) error {
		return source.CheckDefaultPush(ctx, e.Updates[0])
	}
	c := reviewNew(t, cfg)
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	local := receiveAcceptedDefault(t, c, f, branch)
	changes = nil
	want := local
	var notices []gitcache.RefUpdate
	switch mode {
	case "fast-forward", "already tracked":
		f.Write(t, "promoted", []byte("further change"))
		want = f.CommitFile(t, "promoted after local default")
		f.Git(t, f.Work, "push", f.Bare, want+":"+branch)
		if mode == "already tracked" {
			// A prior refresh recorded the new forge head but kept the old public ref.
			f.Git(t, f.Store(), "fetch", f.Bare, want)
			f.Git(t, f.Store(), "update-ref", "refs/oberth/upstream/heads/main", want)
		}
		notices = []gitcache.RefUpdate{{Ref: branch, OldSHA: local, NewSHA: want}}
	case "diverged":
		f.Git(t, f.Work, "checkout", "--detach", f.Commit)
		f.Write(t, "other", []byte("independent"))
		f.Git(t, f.Work, "push", f.Bare, f.CommitFile(t, "diverged")+":"+branch)
	case "missing default":
		f.Git(t, f.Bare, "update-ref", "refs/heads/another", f.Commit)
		f.Git(t, f.Bare, "update-ref", "-d", branch)
	}
	for range 2 {
		if err := c.ForceFetch(t.Context(), gittest.Repository); err != nil {
			t.Fatal(err)
		}
		if got := f.Git(t, f.Store(), "rev-parse", branch); got != want || !slices.Equal(changes, notices) {
			t.Fatalf("public default %s, expected %s, notifications %+v, expected %+v", got, want, changes, notices)
		}
	}
}

func receiveAcceptedDefault(t *testing.T, c *gitcache.Cache, f *gittest.Fixture, branch string) string {
	t.Helper()
	f.Write(t, "accepted", []byte("local default"))
	local := f.CommitFile(t, "accepted default")
	request := gateReceive(f)
	request.AllowDefault, request.AlwaysRun, request.Diagnostics = true, true, io.Discard
	request.Input = receiveRefInput(t, f, gitcache.RefUpdate{Ref: branch, OldSHA: f.Commit, NewSHA: local})
	request.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		return gitcache.ReceiveFeedback{}, nil
	}
	if err := c.Receive(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	return local
}

func TestRefreshFastForwardOnlyAppliesToConfiguredDefault(t *testing.T) {
	t.Parallel()
	f := gittest.New(t)
	const branch = "refs/heads/trunk"
	f.Git(t, f.Bare, "update-ref", branch, f.Commit)
	cfg := reviewConfig(t, f)
	cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
		return gitcache.Remote{URL: f.Bare, DefaultBranch: branch, RepositoryID: 1}, nil
	}
	c := reviewNew(t, cfg)
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	local, next := prepareMirrorAdvance(t, f)
	f.Git(t, f.Store(), "update-ref", branch, local)
	f.Git(t, f.Bare, "update-ref", branch, next)
	if err := c.ForceFetch(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{branch: next, "refs/heads/main": local} {
		if got := f.Git(t, f.Store(), "rev-parse", ref); got != want {
			t.Errorf("%s is %s, expected %s", ref, got, want)
		}
	}
}

func prepareMirrorAdvance(t *testing.T, f *gittest.Fixture) (string, string) {
	t.Helper()
	f.Write(t, "accepted", []byte("local"))
	local := f.CommitFile(t, "accepted locally")
	f.Git(t, f.Store(), "fetch", f.Work, local)
	f.Git(t, f.Store(), "update-ref", "refs/heads/main", local)
	f.Write(t, "next", []byte("forge"))
	next := f.CommitFile(t, "advance at forge")
	f.Git(t, f.Work, "push", f.Bare, "main")
	return local, next
}

func TestInterruptedDefaultAdvanceCannotRestoreOlderTrackingOverLocalHead(t *testing.T) {
	f := gittest.New(t)
	cfg := reviewConfig(t, f)
	cfg.Binary = reviewWrapper(t, f)
	c := reviewNew(t, cfg)
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	local, next := prepareMirrorAdvance(t, f)
	// Stop after the recovery marker is durable but before any ref can move.
	reviewFault(t, f, map[string]any{"args": []string{"update-ref", "--no-deref"}, "stop": true})
	done := make(chan error, 1)
	go func() { done <- c.ForceFetch(t.Context(), gittest.Repository) }()
	reviewKill(t, f)
	if err := <-done; err == nil {
		t.Fatal("interrupted ref transaction succeeded")
	}
	reviewDisarm(t, f)
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c = reviewNew(t, cfg)
	if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/main"); got != local {
		t.Fatal("recovery overwrote an accepted head", got)
	}
	if err := c.ForceFetch(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	if got := f.Git(t, f.Store(), "rev-parse", "refs/heads/main"); got != next {
		t.Fatal("fresh snapshot failed to advance the accepted head", got)
	}
}
