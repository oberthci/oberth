package gitcache_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type evidenceStop struct {
	entered, release chan struct{}
	once             sync.Once
}

func stopEvidence(t *testing.T, c *gitcache.Cache, phase string) *evidenceStop {
	t.Helper()
	s := &evidenceStop{entered: make(chan struct{}, 1), release: make(chan struct{})}
	var captured atomic.Bool
	gitcache.EvidenceBarrier(c, func(at string) {
		if at == phase && captured.CompareAndSwap(false, true) {
			s.entered <- struct{}{}
			<-s.release
		}
	})
	t.Cleanup(s.open)
	return s
}

func (s *evidenceStop) open() { s.once.Do(func() { close(s.release) }) }

func (s *evidenceStop) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.entered:
	case <-t.Context().Done():
		t.Fatal("test cancelled before evidence reached the barrier")
	}
}

func advanceEvidence(x *pinFixture, d time.Duration) time.Time {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.now = x.now.Add(d)
	return x.now
}

func pinCurrent(t *testing.T, x *pinFixture) {
	t.Helper()
	_, reachable, err := x.c.Pin(t.Context(), sourcecontract.Revision{Repository: pinnedPipeline, Commit: x.pipeline.Commit})
	if err != nil || !reachable {
		t.Fatal("current head was not admitted", reachable, err)
	}
}

func producerFetches(t *testing.T, x *pinFixture) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(x.f.Root, "commands.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, x.pipeline.Bare) && strings.Contains(line, `"fetch"`) {
			count++
		}
	}
	return count
}

// Repeated compatible observations cannot starve inventory discovery, even
// when only an expired tracking snapshot establishes the initial equality.
func TestDemandRefreshCommitsAcrossUnchangedHead(t *testing.T) {
	x := newPinFixture(t)
	x.cfg.Binary = reviewWrapper(t, x.f)
	notices := &refNotices{}
	x.cfg.RefChanged = notices.record
	x.start(t)
	advanceEvidence(x, gitcache.CacheTrustWindow)
	for round := range 4 {
		compatibleDemandRound(t, x, round)
	}
	notices.mu.Lock()
	defer notices.mu.Unlock()
	if len(notices.refs) != 3 {
		t.Fatal("notice ownership changed", notices.refs)
	}
}

func compatibleDemandRound(t *testing.T, x *pinFixture, round int) {
	t.Helper()
	ref := fmt.Sprintf("refs/heads/nightly%d", round)
	if round < 3 {
		x.pipeline.Git(t, x.pipeline.Work, "push", x.pipeline.Bare, "HEAD:"+ref)
	}
	observed := advanceEvidence(x, gitcache.RefreshInterval)
	barrier := stopEvidence(t, x.c, "snapshot")
	done := make(chan error, 1)
	before := producerFetches(t, x)
	go func() { done <- x.c.Fetch(t.Context(), pinnedPipeline) }()
	barrier.wait(t)
	headTime := advanceEvidence(x, time.Second)
	for range 3 {
		pinCurrent(t, x)
	}
	_, _, generation, serial := gitcache.EvidenceTimes(x.c, pinnedPipeline)
	advanceEvidence(x, time.Second)
	barrier.open()
	if err := <-done; err != nil {
		t.Fatal("compatible snapshot was discarded", err)
	}
	gitcache.WaitBackground(x.c)
	headAt, snapshotAt, nextGeneration, nextSerial := gitcache.EvidenceTimes(x.c, pinnedPipeline)
	if !headAt.Equal(headTime) || !snapshotAt.Equal(observed) || nextGeneration != generation+1 || nextSerial != serial {
		t.Fatal("import lost/retimed compatible evidence", headAt, snapshotAt, generation, nextGeneration, serial, nextSerial)
	}
	if delta := producerFetches(t, x) - before; delta != 1 {
		t.Fatal("refresh/object work was duplicated", delta)
	}
	if round < 3 {
		assertImportedBranch(t, x, ref)
	}
}

func TestQuietDemandRefreshCommitsAcrossUnchangedHead(t *testing.T) {
	for _, mode := range []string{"resolve", "look", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			checkQuietProgress(t, mode)
		})
	}
}

func readQuietDemand(ctx context.Context, x *pinFixture, mode string) error {
	switch mode {
	case "resolve":
		head, err := x.c.ResolveFresh(ctx, pinnedPipeline, "refs/heads/nightly")
		if err != nil {
			return err
		}
		if head.CommitSHA != x.pipeline.Commit {
			return fmt.Errorf("wrong quiet result: %v", head)
		}
	case "look":
		updates, err := x.c.LookForMissing(ctx, pinnedPipeline)
		if err != nil {
			return err
		}
		if len(updates) != 1 || updates[0].Ref != "refs/heads/nightly" {
			return fmt.Errorf("wrong quiet updates: %v", updates)
		}
	case "unattended":
		return x.c.Fetch(ctx, pinnedPipeline)
	}
	return nil
}

func checkQuietProgress(t *testing.T, mode string) {
	t.Helper()

	x := newPinFixture(t)
	x.cfg.Binary = reviewWrapper(t, x.f)
	notices := &refNotices{}
	x.cfg.RefChanged = notices.record
	x.start(t)
	x.pipeline.Git(t, x.pipeline.Work, "push", x.pipeline.Bare, "HEAD:refs/heads/nightly")
	advanceEvidence(x, gitcache.RefreshInterval)
	barrier := stopEvidence(t, x.c, "snapshot")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	before := producerFetches(t, x)
	go func() { done <- readQuietDemand(ctx, x, mode) }()
	barrier.wait(t)
	pinCurrent(t, x)
	if mode == "unattended" {
		cancel()
		if err := <-done; err == nil {
			t.Fatal("cancelled waiter did not leave")
		}
	}
	barrier.open()
	if mode != "unattended" {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	gitcache.WaitBackground(x.c)
	if delta := producerFetches(t, x) - before; delta != 1 {
		t.Fatal("not one physical fetch", delta)
	}
	notices.mu.Lock()
	defer notices.mu.Unlock()
	want := 0
	if mode == "unattended" {
		want = 1
	}
	if len(notices.refs) != want {
		t.Fatal("quiet/unattended notice ownership changed", notices.refs)
	}
}

func assertImportedBranch(t *testing.T, x *pinFixture, ref string) {
	t.Helper()
	if refHead, err := x.c.ResolveRef(t.Context(), pinnedPipeline, ref); err != nil || refHead.CommitSHA != x.pipeline.Commit {
		t.Fatal("new branch was not imported", refHead, err)
	}
	store := filepath.Join(x.f.Root, "cache", "origin", "team", "pipeline.git")
	if got := x.f.Git(t, store, "rev-parse", "refs/oberth/upstream/heads/"+strings.TrimPrefix(ref, "refs/heads/")); got != x.pipeline.Commit {
		t.Fatal("tracking did not move", got)
	}
}
