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
	"k8s.io/utils/clock"
)

// The native fetch finishes into scratch before the pin's internal wait
// expires. Hold its import so the producer head is still absent from the
// cache, then let virtual time end the wait with the caller still live.
func TestPinOfAHeadTheCacheLacksWaitsForTheRefresh(t *testing.T) {
	contracttest.NativeProcess(t)
	synctest.Test(t, checkPinWaitsForRefresh)
}

func checkPinWaitsForRefresh(t *testing.T) {
	x := newFetchFixture(t, transferring)
	c := x.start(t)
	at := sourcecontract.Revision{Repository: gittest.Repository, Commit: x.f.Commit}
	if _, reachable, err := c.Pin(t.Context(), at); err != nil || !reachable || x.slow.count(t, "object") != 0 {
		t.Fatal("a head the cache has was fetched again", reachable, err, x.slow.count(t, "object"))
	}
	x.advance(t)
	head, snapshot := make(chan struct{}), make(chan struct{})
	read, imported := make(chan struct{}), make(chan struct{})
	releaseRead := sync.OnceFunc(func() { close(read) })
	releaseImport := sync.OnceFunc(func() { close(imported) })
	defer releaseRead()
	defer releaseImport()
	var headOnce sync.Once
	gitcache.EvidenceBarrier(c, func(phase string) {
		switch phase {
		case "head object":
			headOnce.Do(func() { close(head); <-read })
		case "snapshot":
			close(snapshot)
			<-imported
		}
	})
	gitcache.SetHeadWait(c, time.Second)
	gitcache.SetRefreshWait(c, time.Second)
	pin := make(chan error, 1)
	go func() {
		_, _, err := c.Pin(t.Context(), at)
		pin <- err
	}()
	select {
	case <-head:
	case err := <-pin:
		t.Fatal("pin ended before its live head reached the object barrier", err)
	}
	// The head read has answered. Start its missing object's real refresh,
	// and hold only the import, after native Git and its pipe readers finish.
	x.slow.release(t)
	fetch := make(chan error, 1)
	go func() { fetch <- c.Fetch(t.Context(), gittest.Repository) }()
	select {
	case <-snapshot:
	case err := <-fetch:
		t.Fatal("refresh ended before reaching its import barrier", err)
	}
	synctest.Wait()
	if !gitcache.FetchWaiterReady(c, gittest.Repository) {
		t.Fatal("refresh did not consume pack progress before the pin's wait")
	}
	(clock.RealClock{}).Sleep(time.Second)
	releaseRead()
	checkStillUpdating(t, <-pin)
	checkStillUpdating(t, <-fetch)
	if err := t.Context().Err(); err != nil {
		t.Fatal("the internal wait ended the pin's caller context", err)
	}
	releaseImport()
	gitcache.WaitBackground(c)
	if _, reachable, err := c.Pin(t.Context(), at); err != nil || !reachable {
		t.Fatal("the pin was not admitted after the refresh", reachable, err)
	}
	if x.slow.count(t, "refresh") != 1 || x.slow.count(t, "object") != 0 {
		t.Fatal("the producer head was not brought by one refresh", x.slow.count(t, "refresh"), x.slow.count(t, "object"))
	}
}
