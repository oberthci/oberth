package service_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestDirectHeldWaitAcknowledgesPastEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.State, h.Actionable = "expired", false
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		f.holds.setLive(runID, nil)
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
		for i := range 3 {
			call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
			out, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				if out.TimedOut || len(out.HoldEnds) != 1 {
					t.Fatal(out)
				}
				q.AfterHolds = []string{h.ContinuationKey()}
			} else if !out.TimedOut || len(out.HoldEnds) != 0 {
				t.Fatal("past end repeated", i, out)
			}
		}
	})
}

func TestDirectHeldWaitDeliversKnownEndDuringWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 4, AfterHolds: []string{h.ContinuationKey()}}
		call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan waitOutcome, 1)
		go func() { out, err := call(t.Context()); done <- waitOutcome{out, err} }()
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("wait returned before hold ended")
		}
		h.State, h.Actionable = "expired", false
		f.holds.setLive(runID, nil)
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		out := <-done
		if out.err != nil || out.result.TimedOut || len(out.result.HoldEnds) != 1 {
			t.Fatal(out)
		}
		next, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		result, err := execute(t.Context(), next, err)
		if err != nil || !result.TimedOut || len(result.HoldEnds) != 0 {
			t.Fatal(result, err)
		}
	})
}

func TestDirectHeldWaitDeliversEndFromInitialLiveRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		f.holds.Listing = func(ctx context.Context, _ stateport.Run) ([]model.LiveHold, error) {
			h.State, h.Actionable = "expired", false
			return nil, f.s.ObserveHold(ctx, h)
		}
		call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 2, AfterHolds: []string{h.ContinuationKey()}})
		start := time.Now() //nolint:forbidigo // synctest owns this clock.
		out, err := execute(t.Context(), call, err)
		if err != nil || out.TimedOut || len(out.HoldEnds) != 1 || time.Since(start) != 0 { //nolint:forbidigo // synctest owns this clock.
			t.Fatal(out, err)
		}
	})
}

func TestDirectHeldWaitAcknowledgesHistoryAcrossPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := heldFixture(t)
		h := fixtureHold(runID)
		h.State, h.Actionable = "expired", false
		q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
		for i := range 34 {
			h.Generation = int64(i + 1)
			if err := f.s.ObserveHold(t.Context(), h); err != nil {
				t.Fatal(err)
			}
			if i < 33 {
				q.AfterHolds = append(q.AfterHolds, h.ContinuationKey())
			}
		}
		f.holds.setLive(runID, nil)
		call, err := f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		out, err := execute(t.Context(), call, err)
		if err != nil || out.TimedOut || len(out.HoldEnds) != 1 || out.HoldEnds[0].Generation != 34 {
			t.Fatal(out, err)
		}
		q.AfterHolds = out.AfterHolds
		call, err = f.s.PrepareRunWait(t.Context(), workerCaller(), q)
		out, err = execute(t.Context(), call, err)
		if err != nil || !out.TimedOut || len(out.HoldEnds) != 0 {
			t.Fatal(out, err)
		}
	})
}
