package gitcache_test

import (
	"context"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestReceivedConditionRequiresAppliedDefaultAndFreshForge(t *testing.T) {
	for _, name := range []string{"default", "topic", "wrong receive", "rewritten forge", "offline forge"} {
		t.Run(name, func(t *testing.T) { receivedConditionCase(t, name) })
	}
}

func receivedConditionCase(t *testing.T, name string) {
	t.Helper()
	f := gittest.New(t)
	f.Write(t, "next", []byte("new default source"))
	next := f.CommitFile(t, "next")
	c := configuredReceiveCache(t, f, func(cfg *gitcache.Config) {
		cfg.PreReceive = func(context.Context, gitcache.ReceiveEvent, *gitcache.ReceiveSource) error { return nil }
		cfg.Upstream = func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{RepositoryID: 17, URL: f.Bare, DefaultBranch: "refs/heads/main"}, nil
		}
	})
	r := gateReceive(f)
	r.Actor, r.AllowDefault, r.AlwaysRun = "operator", true, true
	ref, old := "refs/heads/main", f.Commit
	if name == "topic" {
		ref, old = "refs/heads/topic", ""
	}
	r.Input = receiveRefInput(t, f, gitcache.RefUpdate{Ref: ref, OldSHA: old, NewSHA: next})
	at := sourcecontract.Revision{Repository: gittest.Repository, Commit: next}
	id, called := "", false
	r.Deliver = func(ctx context.Context, e gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		called, id = true, e.ID
		if name == "wrong receive" {
			id = "unrelated-receive"
		}
		if name == "rewritten forge" {
			orphan := f.Git(t, f.Work, "commit-tree", next+"^{tree}", "-m", "unrelated forge")
			f.Git(t, f.Bare, "fetch", f.Work, "+"+orphan+":refs/heads/main")
		}
		if name == "offline forge" {
			if err := os.Rename(f.Bare, f.Bare+"-offline"); err != nil {
				t.Fatal(err)
			}
		}
		head, reachable, err := c.ReceivedDefaultAncestor(ctx, at, id)
		assertReceivedProof(t, name, next, receivedProof{head, reachable, err})
		return gitcache.ReceiveFeedback{}, nil
	}
	if err := c.Receive(t.Context(), r); err != nil || !called {
		t.Fatal("receive did not reach delivery", called, err)
	}
	if _, allowed, err := c.ReceivedDefaultAncestor(t.Context(), at, id); err == nil && allowed {
		t.Fatal("completed receive proof authorized a later admission")
	}
}

type receivedProof struct {
	head      sourcecontract.Ref
	reachable bool
	err       error
}

func assertReceivedProof(t *testing.T, name, commit string, proof receivedProof) {
	t.Helper()
	if name != "default" {
		if proof.reachable && proof.err == nil {
			t.Error("unproven receive gained conditioned authority", name)
		}
		return
	}
	if proof.err != nil || !proof.reachable || proof.head.Name != "refs/heads/main" || proof.head.CommitSHA != commit {
		t.Error("applied default push lost its post-push proof", proof.reachable, proof.err)
	}
}
