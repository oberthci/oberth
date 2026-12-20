package gitcache_test

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/contracttest"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// A forge that answers the head read decides, also when the transfer of its
// head does not finish within the head wait: a commit the forge's rewritten
// default branch no longer holds is refused (the copy is still updating),
// never admitted from the older head the cache holds.
func TestAnsweredHeadDecidesWhileItsTransferRuns(t *testing.T) {
	contracttest.NativeProcess(t)
	synctest.Test(t, checkAnsweredHeadWhileFetching)
}

func checkAnsweredHeadWhileFetching(t *testing.T) {
	t.Helper()
	x := newFetchFixture(t, transferring)
	f := x.f
	f.Write(t, "removed", []byte("a commit the forge drops"))
	removed := f.CommitFile(t, "removed upstream later")
	f.Git(t, f.Work, "push", f.Bare, "main")
	c := x.start(t)
	f.Git(t, f.Work, "reset", "-q", "--hard", f.Commit)
	f.Write(t, "rewritten", []byte("the forge's new history"))
	f.CommitFile(t, "rewritten head")
	f.Git(t, f.Work, "push", "-q", "--force", f.Bare, "main")
	x.mu.Lock()
	x.now = x.now.Add(gitcache.RefreshInterval)
	x.mu.Unlock()
	entered, imported := make(chan struct{}), make(chan struct{})
	allowImport := sync.OnceFunc(func() { close(imported) })
	defer allowImport()
	gitcache.EvidenceBarrier(c, func(phase string) {
		if phase == "snapshot" {
			close(entered)
			<-imported
		}
	})
	// Let native Git finish. Hold the import while the virtual proof clock runs.
	x.slow.release(t)
	gitcache.SetRefreshWait(c, 3*time.Second)
	head, reachable, err := c.DefaultAncestor(t.Context(), sourcecontract.Revision{Repository: gittest.Repository, Commit: removed})
	if reachable || err == nil {
		t.Fatal("a commit the answered forge head excludes was admitted from the cache", head, err)
	}
	checkStillUpdating(t, err)
	select {
	case <-entered:
	default:
		t.Fatal("the fetch did not reach snapshot import")
	}
	allowImport()
	gitcache.WaitBackground(c)
}

// A forge that answers that its default branch is gone decides as well: when
// the second listing, which tells an empty forge from a deleted default
// branch, does not finish within the head wait, the pin is not reachable and
// is never decided from the head the cache holds.
func TestAnsweredAbsenceDecidesWhileTheListingRuns(t *testing.T) {
	x := newPinFixture(t)
	x.start(t)
	gitcache.SetHeadWait(x.c, 30*time.Second)
	gitcache.SetRefreshWait(x.c, 30*time.Second)
	f := x.pipeline
	f.Git(t, f.Work, "push", "-q", f.Bare, "main:refs/heads/other")
	f.Git(t, f.Bare, "update-ref", "-d", "refs/heads/main")
	x.forge.arm(t, "pipeline")
	x.forge.holdOnly(t, "refs/heads/*")
	_, reachable, err := x.c.Pin(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: f.Commit})
	if reachable || err != nil {
		t.Fatal("a pin of a deleted default branch was decided from the cache", reachable, err)
	}
}
