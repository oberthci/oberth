package gitcache_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// A caller whose own context ends before its head wait (a cancelled request,
// an admission at its deadline) does not mark the forge's head read as
// unanswered: the next caller waits for the read, and the forge's rewritten
// head refuses a commit the cache still holds, instead of the cache deciding
// at once.
func TestShortCallerDoesNotMarkTheHeadReadUnanswered(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	x.forge.arm(t, "none")
	f := x.pipeline
	removed := f.Commit
	f.Write(t, "rewritten", []byte("history without the removed commit"))
	f.Git(t, f.Work, "checkout", "-q", "--orphan", "rewritten")
	rewritten := f.CommitFile(t, "rewritten root")
	f.Git(t, f.Work, "push", "-q", "--force", f.Bare, rewritten+":refs/heads/main")
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/main^{}")
	gitcache.SetHeadWait(x.c, 30*time.Second)
	gitcache.SetRefreshWait(x.c, 30*time.Second)
	at := sourcecontract.Revision{Repository: pinnedPipeline, Commit: removed}
	short, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	first := make(chan pinResult, 1)
	go func() {
		id, reachable, err := x.c.Pin(short, at)
		first <- pinResult{id: id, reachable: reachable, err: err}
	}()
	waitHeadPin(t, x, first)
	// The short caller's own deadline ends it, so its wait reports
	// DeadlineExceeded while its context is no longer live.
	cancel(context.DeadlineExceeded)
	<-first
	second := asyncPin(t, x, removed)
	waitHeadPin(t, x, second)
	x.forge.releaseOne()
	if got := <-second; got.reachable {
		t.Fatal("a commit the forge's answered head excludes was decided from the cache after a short caller left", got.err)
	}
}

func waitHeadPin(t *testing.T, x *pinFixture, result <-chan pinResult) {
	t.Helper()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	watchdog := time.NewTimer(30 * time.Second)
	defer watchdog.Stop()
	for gitcache.HeadWaiters(x.c, pinnedPipeline) != 1 {
		select {
		case got := <-result:
			t.Fatal("pin decided before joining the held head read", got)
		case <-tick.C:
		case <-watchdog.C:
			t.Fatal("pin did not join the held head read")
		}
	}
}
