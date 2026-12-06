//go:build linux

package gitcache_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestReviewReceivedProofUsesIndependentWait(t *testing.T) {
	c, at, id, forge := receivedProofWaitFixture(t)
	next := at.Commit
	if _, reachable, err := c.DefaultAncestor(t.Context(), at); err != nil || reachable {
		t.Fatal("an unpublished post-push head passed the ordinary ancestry rule", reachable, err)
	}
	assertReceivedProof(t, "default", next, readReceivedProof(t.Context(), c, at, id))
	forge.arm(t)
	forge.holdOnly(t, "ls-remote")
	for attempt := 1; attempt <= 2; attempt++ {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan receivedProof, 1)
		go func() { done <- readReceivedProof(ctx, c, at, id) }()
		waitReceivedProof(t, forge, attempt)
		if attempt == 2 {
			cancel()
		}
		// The caller has ended before the forge can answer, while the independent
		// proof still owns its wait. No competing 100ms/400ms timers decide this.
		forge.releaseOne()
		checkSlowReceivedProof(t, next, <-done)
	}
	forge.failWith(t, "forge read failed")
	proof := readReceivedProof(t.Context(), c, at, id)
	if proof.err == nil || proof.reachable || proof.head.Name != "" {
		t.Fatalf("failed forge read used a previous receive proof: %+v", proof)
	}
}

func readReceivedProof(ctx context.Context, c *gitcache.Cache, at sourcecontract.Revision, id string) receivedProof {
	head, reachable, err := c.ReceivedDefaultAncestor(ctx, at, id)
	return receivedProof{head, reachable, err}
}

func receivedProofWaitFixture(t *testing.T) (*gitcache.Cache, sourcecontract.Revision, string, *silentForge) {
	t.Helper()
	f := gittest.New(t)
	f.Write(t, "next", []byte("new default source"))
	next := f.CommitFile(t, "next")
	var forge *silentForge
	c := configuredReceiveCache(t, f, func(cfg *gitcache.Config) {
		forge = holdForges(t, cfg, f.Binary, map[string]string{"origin": f.Bare})
		cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
		cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{RepositoryID: 17, URL: f.Bare, DefaultBranch: "refs/heads/main"}, nil
		}
	})
	t.Cleanup(forge.release)
	gitcache.SetRefreshWait(c, 3*time.Second)
	f.Git(t, f.Store(), "fetch", f.Work, "+"+next+":refs/heads/main")
	id := strings.Repeat("ab", 16)
	record := gitcache.Reservation{
		State: "ready", AllowDefault: true, AlwaysRun: true,
		Prepared: map[string]struct{}{"refs/heads/main": {}}, Before: map[string]string{"refs/heads/main": f.Commit},
		Event: gitcache.ReceiveEvent{ID: id, Actor: "operator", Fingerprint: "key", Repository: gittest.Repository,
			Admission: gitcache.ReleaseAdmission{DefaultBranch: "refs/heads/main", SHA: f.Commit},
			Updates:   []gitcache.RefUpdate{{Ref: "refs/heads/main", OldSHA: f.Commit, NewSHA: next}}},
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.Store(), "oberth-receive.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	at := sourcecontract.Revision{Repository: gittest.Repository, Commit: next}
	return c, at, id, forge
}

func checkSlowReceivedProof(t *testing.T, next string, proof receivedProof) {
	t.Helper()
	if proof.err != nil || !proof.reachable || proof.head.CommitSHA != next {
		t.Fatalf("healthy post-receive proof still clipped: head=%+v reachable=%v error=%v", proof.head, proof.reachable, proof.err)
	}
}

func waitReceivedProof(t *testing.T, forge *silentForge, calls int) {
	t.Helper()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	watchdog := time.NewTimer(5 * time.Second)
	defer watchdog.Stop()
	for forge.asked(t, "origin") != calls {
		select {
		case <-tick.C:
		case <-watchdog.C:
			t.Fatal("proof did not reach the held forge")
		}
	}
}
