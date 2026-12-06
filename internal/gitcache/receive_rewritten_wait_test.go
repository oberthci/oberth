//go:build linux

package gitcache_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

// A fresh cached head cannot replace the live head when checking a rewritten
// default update: wait for the healthy slow forge and refuse its excluded tip.
func TestDefaultPushWaitsForSlowRewrittenHead(t *testing.T) {
	x := newPinFixture(t)
	x.cfg.PreReceive = func(ctx context.Context, e gitcache.ReceiveEvent, s *gitcache.ReceiveSource) error {
		checked := make(chan error, 1)
		go func() { checked <- s.CheckDefaultPush(ctx, e.Updates[0]) }()
		if err := waitHeadCaller(x.c, e.Repository, checked); err != nil {
			x.forge.releaseOne()
			return err
		}
		x.forge.releaseOne()
		return <-checked
	}
	x.start(t)
	// Any wait bounded by the head wait has expired before the forge answers.
	gitcache.SetHeadWait(x.c, time.Nanosecond)
	x.forge.holdOnly(t, "ls-remote")
	x.f.Write(t, "next", []byte("extends the cached head"))
	next := x.f.CommitFile(t, "extend cached head")
	x.f.Git(t, x.f.Work, "checkout", "-q", "--orphan", "rewritten")
	x.f.Write(t, "rewrite", []byte("independent forge history"))
	rewritten := x.f.CommitFile(t, "rewrite forge head")
	x.f.Git(t, x.f.Work, "push", "-q", "--force", x.f.Bare, rewritten+":refs/heads/main")
	var diagnostics strings.Builder
	r := gateReceive(x.f)
	r.AlwaysRun, r.AllowDefault = true, true
	r.Input = receiveRefInput(t, x.f, gitcache.RefUpdate{Ref: "refs/heads/main", NewSHA: next})
	r.Output, r.Diagnostics = io.Discard, &diagnostics
	delivered := false
	r.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		delivered = true
		return gitcache.ReceiveFeedback{}, nil
	}
	err := x.c.Receive(t.Context(), r)
	if err == nil || delivered || !strings.Contains(err.Error(), "push is not a fast-forward") {
		t.Fatalf("held rewritten head did not decide: delivered=%t err=%v\n%s", delivered, err, diagnostics.String())
	}
	if got := x.f.Git(t, x.f.Store(), "rev-parse", "refs/heads/main"); got != x.f.Commit {
		t.Fatal("rewritten-head refusal moved the received ref", got)
	}
	if got := x.forge.asked(t, "consumer"); got != 1 {
		t.Fatal("rewritten-head check did not reuse one exchange", got)
	}
}

func TestDefaultPushRequiresLiveHeadDespiteRecentCache(t *testing.T) {
	for _, saved := range []bool{false, true} {
		name := "snapshot"
		if saved {
			name = "saved head"
		}
		t.Run(name, func(t *testing.T) { checkDefaultPushRequiresLiveHead(t, saved) })
	}
}

func checkDefaultPushRequiresLiveHead(t *testing.T, saved bool) {
	t.Helper()
	x := newPinFixture(t)
	x.cfg.PreReceive = func(ctx context.Context, e gitcache.ReceiveEvent, s *gitcache.ReceiveSource) error {
		return s.CheckDefaultPush(ctx, e.Updates[0])
	}
	x.start(t)
	if saved {
		x.forge.arm(t, "none")
		if err := x.c.DefaultHead(t.Context(), gittest.Repository); err != nil {
			t.Fatal(err)
		}
		x.forge.arm(t)
	}
	x.f.Write(t, "next", []byte("extends the cached head"))
	next := x.f.CommitFile(t, "extend cached head")
	r := gateReceive(x.f)
	r.AlwaysRun, r.AllowDefault = true, true
	r.Input = receiveRefInput(t, x.f, gitcache.RefUpdate{Ref: "refs/heads/main", NewSHA: next})
	r.Output, r.Diagnostics = io.Discard, io.Discard
	delivered := false
	r.Deliver = func(context.Context, gitcache.ReceiveEvent) (gitcache.ReceiveFeedback, error) {
		delivered = true
		return gitcache.ReceiveFeedback{}, nil
	}
	err := x.c.Receive(t.Context(), r)
	if err == nil || delivered || !strings.Contains(err.Error(), gitcache.ReasonForgeSilent) {
		t.Fatalf("cached head replaced the live rewritten-head check: delivered=%t err=%v", delivered, err)
	}
	if got := x.f.Git(t, x.f.Store(), "rev-parse", "refs/heads/main"); got != x.f.Commit {
		t.Fatal("silent-forge refusal moved the received ref", got)
	}
}
