package service_test

import (
	"context"
	"encoding/json"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestWaitContinuationDoesNotPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.Actionable, h.Reason = false, "native deadline too soon"
		var reads atomic.Int64
		f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			reads.Add(1)
			return []model.LiveHold{h}, nil
		}
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 8, AfterHolds: []string{h.ContinuationKey()}}
		call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan waitOutcome, 1)
		go func() { result, err := call(t.Context()); done <- waitOutcome{result, err} }()
		synctest.Wait()
		before, holds := f.store.Calls(), reads.Load()
		<-time.NewTimer(7 * time.Second).C
		synctest.Wait()
		if len(done) != 0 || !reflect.DeepEqual(before, f.store.Calls()) || reads.Load() != holds {
			t.Fatal("quiet continuation added reads", before, f.store.Calls(), holds, reads.Load())
		}
		result := <-done
		if result.err != nil || !result.result.TimedOut || reads.Load() != holds+1 {
			t.Fatal("continuation missed deadline or added final reads", result, reads.Load())
		}
		t.Logf("known refusal: 7 quiet virtual seconds, zero extra store/hold reads; 8s deadline, one final hold read")
	})
}

func TestWaitAfterHoldsValidation(t *testing.T) {
	f, _, _ := observationHoldFixture(t)
	for _, q := range []apicontract.RunWaitArgs{
		{ID: runID, Until: "any", AfterHolds: []string{"node:uid:1"}},
		{ID: runID, Until: "finished", AfterHolds: []string{"node:uid:1"}},
		{ID: runID, Until: "held", AfterHolds: make([]string, 257)},
	} {
		_, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		requireCode(t, err, publicerr.InvalidInput)
	}
	q := apicontract.RunWaitArgs{ID: runID, Until: "held", AfterHolds: []string{"node:uid:1"}}
	raw, _ := json.Marshal(q)
	_, err := f.s.CreateTask(t.Context(), workerCaller(), "run_wait", raw)
	requireCode(t, err, publicerr.InvalidInput)
}
