package service_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type sharingRead struct {
	serviceFixture *fixture
	reads          atomic.Int64
	release        chan struct{}
	results        chan sharingResult
}

type sharingResult struct {
	page  apicontract.EventResult
	err   error
	actor actor.Actor
}

func sharingFixture(t *testing.T) *sharingRead {
	t.Helper()
	h := &sharingRead{serviceFixture: setup(t), release: make(chan struct{}), results: make(chan sharingResult, 20)}
	f := h.serviceFixture
	f.seed("running")
	f.c.Events = eventHook{EventStore: f.store, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
		page, err := f.store.Events(ctx, q)
		h.reads.Add(1)
		select {
		case <-h.release:
			return page, err
		case <-ctx.Done():
			return model.EventPage{}, ctx.Err()
		}
	}}
	f.restart(t)
	return h
}

func (h *sharingRead) start(ctx context.Context, a actor.Actor, q apicontract.EventsWaitArgs) {
	q.Snapshot = true
	if q.AfterID == nil {
		q.AfterID = new(int64(0))
	}
	go func() {
		f := h.serviceFixture
		call, err := f.s.PrepareEventsWait(ctx, apicontract.Caller{Actor: a}, q)
		var page apicontract.EventResult
		if err == nil {
			page, err = call(ctx)
		}
		h.results <- sharingResult{page: page, err: err, actor: a}
	}()
}

func TestObserverReadSharing(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"cancellation-copies-and-no-cache", checkSharedCancellation},
		{"dirty-empty-read", checkSharedDirtyRead},
		{"commit-before-join", checkSharedLateJoin},
	} {
		t.Run(tc.name, func(t *testing.T) { synctest.Test(t, tc.run) })
	}
}

func checkSharedCancellation(t *testing.T) {
	t.Helper()
	h := sharingFixture(t)
	h.serviceFixture.store.native.SeedEvent(event(0))
	first, cancel := context.WithCancel(t.Context())
	h.start(first, caller(), apicontract.EventsWaitArgs{})
	synctest.Wait()
	for range 2 {
		h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
	}
	synctest.Wait()
	if n := h.reads.Load(); n != 1 {
		t.Fatal("identical reads were not shared", n)
	}
	cancel()
	synctest.Wait()
	if r := <-h.results; !errors.Is(r.err, context.Canceled) {
		t.Fatal("canceled consumer", r)
	}
	close(h.release)
	synctest.Wait()
	a, b := <-h.results, <-h.results
	if a.err != nil || b.err != nil || len(a.page.Events) != 1 || len(b.page.Events) != 1 {
		t.Fatal(a, b)
	}
	a.page.Events[0].Summary = "changed by consumer"
	if b.page.Events[0].Summary == a.page.Events[0].Summary {
		t.Fatal("consumers share mutable data")
	}
	h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
	synctest.Wait()
	if r := <-h.results; r.err != nil || h.reads.Load() != 2 {
		t.Fatal("completed read was cached", r)
	}
}

func checkSharedDirtyRead(t *testing.T) {
	t.Helper()
	h := sharingFixture(t)
	h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
	synctest.Wait()
	h.serviceFixture.store.native.SeedEvent(event(0))
	close(h.release)
	synctest.Wait()
	if r := <-h.results; r.err != nil || len(r.page.Events) != 1 || h.reads.Load() != 2 {
		t.Fatal("commit during read was lost", r, h.reads.Load())
	}
}

func checkSharedLateJoin(t *testing.T) {
	t.Helper()
	h := sharingFixture(t)
	h.serviceFixture.store.native.SeedEvent(event(0))
	h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
	synctest.Wait()
	h.serviceFixture.store.native.SeedEvent(event(1))
	h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
	synctest.Wait()
	if n := h.reads.Load(); n != 2 {
		t.Fatal("post-commit reader joined an old snapshot", n)
	}
	close(h.release)
	synctest.Wait()
	a, b := <-h.results, <-h.results
	if a.err != nil || b.err != nil || len(a.page.Events)+len(b.page.Events) != 3 {
		t.Fatal("captured upper cursors changed", a, b)
	}
}

func TestObserverReadSharingScopeAndCursors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := sharingFixture(t)
		f := h.serviceFixture
		f.store.native.SeedEvent(event(0))
		f.store.native.SeedEvent(event(1))
		private := f.seed("running")
		private.ID, private.Repo = "bbbbbbbb000000000000000000000003", "private/team/hidden"
		f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "private", Name: "hidden", Canonical: private.Repo})
		f.store.native.SeedRun(private)
		e := event(2)
		e.Repo, e.RunID = private.Repo, private.ID
		f.store.native.SeedEvent(e)
		other := caller()
		other.Identity, other.Fingerprint = "second", "second"
		hidden := caller()
		hidden.Fingerprint, hidden.Scope = "hidden", []string{"private"}
		for _, a := range []actor.Actor{other, hidden} {
			f.store.Actors[a.Fingerprint] = a
		}
		for _, input := range []struct {
			actor actor.Actor
			q     apicontract.EventsWaitArgs
		}{
			{caller(), apicontract.EventsWaitArgs{}}, {other, apicontract.EventsWaitArgs{}},
			{hidden, apicontract.EventsWaitArgs{}}, {caller(), apicontract.EventsWaitArgs{AfterID: new(int64(1))}},
		} {
			h.start(t.Context(), input.actor, input.q)
		}
		synctest.Wait()
		if n := h.reads.Load(); n != 4 {
			t.Fatal("different actors or cursors shared a read", n)
		}
		close(h.release)
		synctest.Wait()
		counts := map[int]int{}
		for range 4 {
			counts[checkSharedScopeResult(t, <-h.results)]++
		}
		if counts[1] != 2 || counts[2] != 2 {
			t.Fatal("scope or cursor contamination", counts)
		}
	})
}

func checkSharedScopeResult(t *testing.T, r sharingResult) int {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	for _, e := range r.page.Events {
		if !r.actor.CanTouchRepository(e.Repo) {
			t.Fatal("foreign event delivered", r)
		}
	}
	return len(r.page.Events)
}

func TestObserverReadSharingRevocation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := sharingFixture(t)
		f := h.serviceFixture
		f.store.native.SeedEvent(event(0))
		for range 2 {
			h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
		}
		synctest.Wait()
		f.store.mu.Lock()
		delete(f.store.Actors, caller().Fingerprint)
		f.store.mu.Unlock()
		close(h.release)
		synctest.Wait()
		for range 2 {
			if r := <-h.results; r.err == nil || len(r.page.Events) != 0 {
				t.Fatal("revoked consumer received shared data", r)
			}
		}
	})
}
