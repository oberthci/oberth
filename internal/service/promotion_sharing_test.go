package service_test

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPromotionWaitAuthorityPerPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := setup(t)
		p := model.Promotion{ID: "pending", Repo: repository, ResultSHA: head, Actor: caller().Identity, Caller: caller(), Status: model.PromotionPending}
		if err := f.store.PreparePromotion(t.Context(), stateport.Action{Actor: caller().Identity}, p); err != nil {
			t.Fatal(err)
		}
		call, err := f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteStatusArgs{ID: p.ID})
		if err != nil {
			t.Fatal(err)
		}
		before := f.store.Calls()["Current"]
		done := make(chan error, 1)
		go func() { _, err := call(t.Context()); done <- err }()
		synctest.Wait()
		if n := f.store.Calls()["Current"] - before; n != 1 {
			t.Fatal("pending promotion pass repeated authorization", n)
		}
		if err := f.store.FinishPromotion(t.Context(), stateport.Action{Actor: caller().Identity}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionFailed}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if n := f.store.Calls()["Current"] - before; n != 3 {
			t.Fatal("settled promotion pass must authorize read and delivery", n)
		}
	})
}

func TestPromotionWaitSharesCurrentActor(t *testing.T) {
	synctest.Test(t, checkPromotionCurrentActor)
}

func checkPromotionCurrentActor(t *testing.T) {
	t.Helper()
	f := setup(t)
	p := model.Promotion{ID: "current", Repo: repository, ResultSHA: head, Actor: caller().Identity, Caller: caller(), Status: model.PromotionPending}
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
		value, err := f.store.Promotion(ctx, id)
		if observing.Load() {
			reads.Add(1)
			<-release
		}
		return value, err
	}}
	f.restart(t)
	calls := make([]apicontract.Call[apicontract.PromotionWaitResult], 2)
	for i := range calls {
		var err error
		calls[i], err = f.s.PreparePromoteStatus(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.PromoteStatusArgs{ID: p.ID})
		if err != nil {
			t.Fatal(err)
		}
		current := caller()
		current.Scope = []string{"origin", "private"}
		f.store.Actors[current.Fingerprint] = current
	}
	observing.Store(true)
	done := make(chan error, 2)
	for _, call := range calls {
		go func() { r, err := call(t.Context()); checkSharedPromotionResult(t, r, err); done <- err }()
	}
	synctest.Wait()
	count := reads.Load()
	close(release)
	synctest.Wait()
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatal("promotion sharing used a prepared actor instead of current authority", count)
	}
}
