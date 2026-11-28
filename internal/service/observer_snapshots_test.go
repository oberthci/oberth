package service_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestObserverReadSharingRunSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.seed("passed")
		release := make(chan struct{})
		var reads atomic.Int64
		f.c.Runs = stateReadHook{RunStore: f.store, read: func(ctx context.Context, id string) (stateport.RunState, error) {
			r, err := f.store.RunState(ctx, id)
			reads.Add(1)
			select {
			case <-release:
				return r, err
			case <-ctx.Done():
				return stateport.RunState{}, ctx.Err()
			}
		}}
		f.restart(t)
		done := make(chan error, 2)
		for range 2 {
			go func() {
				r, err := f.s.RunWait(t.Context(), caller(), viewQuery{ID: runID}, time.Minute)
				if err == nil && (r.Run == nil || r.Run.Status != "passed") {
					t.Error("run result lost", r)
				}
				done <- err
			}()
		}
		synctest.Wait()
		if n := reads.Load(); n != 1 {
			t.Fatal("run snapshots did not share a read", n)
		}
		close(release)
		synctest.Wait()
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	})
}

type scopedSharingEvents struct {
	service.EventStore
	t             *testing.T
	registrations atomic.Int64
}

func (e *scopedSharingEvents) Subscribe(scope stateport.ChangeScope) stateport.Subscription {
	e.registrations.Add(1)
	if len(scope.Runs) != 1 || len(scope.Invalidations) != 1 || len(scope.Repositories) != 0 || scope.All {
		e.t.Error("run read registered outside its canonical target", scope)
	}
	return e.EventStore.Subscribe(scope)
}

func TestObserverReadSharingBoundedRunScope(t *testing.T) {
	f := setup(t)
	f.seed("running")
	for i := range 80 {
		name := fmt.Sprint("other", i)
		f.store.native.SeedRepository(stateport.Repository{ID: int64(i + 2), Upstream: "origin", Name: name, Canonical: "origin/team/" + name})
	}
	f.store.native.SeedEvent(event(0))
	events := &scopedSharingEvents{EventStore: f.store, t: t}
	f.c.Events = events
	f.restart(t)
	call, err := f.s.PrepareEventsWait(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.EventsWaitArgs{AfterID: new(int64(0)), Snapshot: true, RunIDs: []string{runID}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := call(t.Context())
	if err != nil || len(r.Events) != 1 || events.registrations.Load() != 1 {
		t.Fatal("bounded run snapshot", r, err)
	}
}

func TestObserverReadSharingPromotionSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		f.seed("passed")
		p := model.Promotion{ID: "shared", Repo: repository, ResultSHA: head, Actor: caller().Identity, Caller: caller(), Status: model.PromotionPending}
		if err := f.store.PreparePromotion(t.Context(), stateport.Action{Actor: caller().Identity}, p); err != nil {
			t.Fatal(err)
		}
		if err := f.store.FinishPromotion(t.Context(), stateport.Action{Actor: caller().Identity}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionFailed}); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		var reads atomic.Int64
		var observing atomic.Bool
		f.c.Promotions = promotionReadHook{PromotionStore: f.store, read: func(ctx context.Context, id string) (model.Promotion, error) {
			r, err := f.store.Promotion(ctx, id)
			if !observing.Load() {
				return r, err
			}
			reads.Add(1)
			select {
			case <-release:
				return r, err
			case <-ctx.Done():
				return model.Promotion{}, ctx.Err()
			}
		}}
		f.restart(t)
		calls := sharedPromotionCalls(t, f, p.ID)
		observing.Store(true)
		done := make(chan error, 2)
		for _, call := range calls {
			go func() {
				r, err := call(t.Context())
				checkSharedPromotionResult(t, r, err)
				done <- err
			}()
		}
		synctest.Wait()
		if n := reads.Load(); n != 1 {
			t.Fatal("promotion snapshots did not share a read", n)
		}
		close(release)
		synctest.Wait()
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	})
}

func sharedPromotionCalls(t *testing.T, f *fixture, id string) []apicontract.Call[apicontract.PromotionWaitResult] {
	t.Helper()
	calls := make([]apicontract.Call[apicontract.PromotionWaitResult], 2)
	for i := range calls {
		call, err := f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteStatusArgs{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		calls[i] = call
	}
	return calls
}

func checkSharedPromotionResult(t *testing.T, r apicontract.PromotionWaitResult, err error) {
	t.Helper()
	if err == nil && (r.Promotion == nil || r.Promotion.Status != model.PromotionFailed) {
		t.Error("promotion result lost", r)
	}
}
