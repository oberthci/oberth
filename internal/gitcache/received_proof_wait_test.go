//go:build linux

package gitcache_test

import (
	"context"
	"encoding/json"
	"fmt"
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
	c, at, id, marker := receivedProofWaitFixture(t)
	next := at.Commit
	if _, reachable, err := c.DefaultAncestor(t.Context(), at); err != nil || reachable {
		t.Fatal("an unpublished post-push head passed the ordinary ancestry rule", reachable, err)
	}
	assertReceivedProof(t, "default", next, readReceivedProof(t.Context(), c, at, id))
	if err := os.WriteFile(marker, []byte("slow"), 0600); err != nil {
		t.Fatal(err)
	}
	proof := readReceivedProof(t.Context(), c, at, id)
	checkSlowReceivedProof(t, next, proof)
	// This caller expires during the same healthy injected slow head exchange.
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	proof = readReceivedProof(ctx, c, at, id)
	checkSlowReceivedProof(t, next, proof)
	if err := os.WriteFile(marker, []byte("fail"), 0600); err != nil {
		t.Fatal(err)
	}
	proof = readReceivedProof(t.Context(), c, at, id)
	if proof.err == nil || proof.reachable || proof.head.Name != "" {
		t.Fatalf("failed forge read used a previous receive proof: %+v", proof)
	}
}

func readReceivedProof(ctx context.Context, c *gitcache.Cache, at sourcecontract.Revision, id string) receivedProof {
	head, reachable, err := c.ReceivedDefaultAncestor(ctx, at, id)
	return receivedProof{head, reachable, err}
}

func receivedProofWaitFixture(t *testing.T) (*gitcache.Cache, sourcecontract.Revision, string, string) {
	t.Helper()
	f := gittest.New(t)
	f.Write(t, "next", []byte("new default source"))
	next := f.CommitFile(t, "next")
	marker := filepath.Join(f.Root, "proof-mode")
	binary := filepath.Join(f.Root, "proof-git")
	body := fmt.Sprintf("#!/bin/sh\nfor arg do\n if [ \"$arg\" = ls-remote ] && [ -f '%s' ]; then\n case $(cat '%s') in slow) sleep 0.4;; fail) exit 1;; esac\n fi\ndone\nexec '%s' \"$@\"\n", marker, marker, f.Binary)
	if err := os.WriteFile(binary, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	c := configuredReceiveCache(t, f, func(cfg *gitcache.Config) {
		cfg.Binary = binary
		cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
		cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{RepositoryID: 17, URL: f.Bare, DefaultBranch: "refs/heads/main"}, nil
		}
	})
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
	return c, at, id, marker
}

func checkSlowReceivedProof(t *testing.T, next string, proof receivedProof) {
	t.Helper()
	if proof.err != nil || !proof.reachable || proof.head.CommitSHA != next {
		t.Fatalf("healthy post-receive proof still clipped: head=%+v reachable=%v error=%v", proof.head, proof.reachable, proof.err)
	}
}
