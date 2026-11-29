package service_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Unregistering an unrelated repository leaves a broad reader's authority intact.
func TestReviewProbeBroadReadSurvivesRepositoryRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := sharingFixture(t)
		f := h.serviceFixture
		f.store.native.SeedRepository(stateport.Repository{Upstream: "origin", Name: "other", Canonical: "origin/team/other"})
		widget, err := f.store.Repository(t.Context(), repository, nil)
		if err != nil {
			t.Fatal(err)
		}
		h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
		synctest.Wait()
		f.store.native.SeedRepositories([]stateport.Repository{widget})
		f.store.native.SeedEvent(event(0))
		close(h.release)
		synctest.Wait()
		r := <-h.results
		if r.err != nil || len(r.page.Events) != 1 {
			t.Fatal("unrelated repository removal refused a broad event read", r.err, len(r.page.Events), h.reads.Load())
		}
	})
}

func TestObserverReadSharingSelectedRepositoryRemoval(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    apicontract.EventsWaitArgs
	}{
		{"repository", apicontract.EventsWaitArgs{Repos: []string{repository}}},
		{"run", apicontract.EventsWaitArgs{RunIDs: []string{runID}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := sharingFixture(t)
				h.start(t.Context(), caller(), tc.q)
				synctest.Wait()
				h.serviceFixture.store.native.SeedRepositories(nil)
				h.serviceFixture.store.native.SeedEvent(event(0))
				close(h.release)
				synctest.Wait()
				if r := <-h.results; r.err == nil || h.reads.Load() != 1 {
					t.Fatal("removed selected repository allowed a dirty reread", r.err, h.reads.Load())
				}
			})
		})
	}
}

func TestObserverReadSharingSelectorIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := sharingFixture(t)
		h.start(t.Context(), caller(), apicontract.EventsWaitArgs{Own: true})
		h.start(t.Context(), caller(), apicontract.EventsWaitArgs{Repos: []string{repository}, Own: true})
		synctest.Wait()
		if n := h.reads.Load(); n != 2 {
			t.Fatal("implicit and explicit selectors shared a recheck", n)
		}
		close(h.release)
		synctest.Wait()
		for range 2 {
			if r := <-h.results; r.err != nil {
				t.Fatal(r.err)
			}
		}
	})
}

func TestObserverReadSharingFutureSelectedRepositoryRemoval(t *testing.T) {
	for _, tc := range []struct {
		name string
		q    apicontract.EventsWaitArgs
	}{
		{"repository", apicontract.EventsWaitArgs{Repos: []string{repository}}},
		{"run", apicontract.EventsWaitArgs{RunIDs: []string{runID}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := sharingFixture(t)
				f := h.serviceFixture
				done := make(chan error, 1)
				go func() {
					_, err := f.s.PrepareEventsWait(t.Context(), apicontract.Caller{Actor: caller()}, tc.q)
					done <- err
				}()
				synctest.Wait()
				f.store.native.SeedRepositories(nil)
				f.store.native.SeedEvent(event(0))
				close(h.release)
				synctest.Wait()
				if err := <-done; err == nil || h.reads.Load() != 1 {
					t.Fatal("future baseline reread a removed selected repository", err, h.reads.Load())
				}
			})
		})
	}
}

func TestObserverReadSharingDirtyCatalogCost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := sharingFixture(t)
		f := h.serviceFixture
		var before map[string]int
		store := f.c.Events
		f.c.Events = eventHook{EventStore: store, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
			calls := f.store.Calls()
			if h.reads.Load() == 0 {
				before = calls
			} else {
				for _, name := range []string{"Repository", "RepositoryScope"} {
					if calls[name] != before[name] {
						t.Error("broad dirty reread walked the catalogue", name, before[name], calls[name])
					}
				}
			}
			return store.Events(ctx, q)
		}}
		f.restart(t)
		h.start(t.Context(), caller(), apicontract.EventsWaitArgs{})
		synctest.Wait()
		f.store.native.SeedEvent(event(0))
		close(h.release)
		synctest.Wait()
		if r := <-h.results; r.err != nil || len(r.page.Events) != 1 || h.reads.Load() != 2 {
			t.Fatal("dirty read did not deliver the committed event", r.err, h.reads.Load())
		}
	})
}
