package service_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestPendingReleaseThenHoldEnds(t *testing.T) {
	for _, outcome := range []string{"cancelled", "expired"} {
		for _, claimed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/claimed=%t", outcome, claimed), func(t *testing.T) {
				f, db, h := endingFixture(t)
				if claimed {
					claimEndingHold(t, f)
				}
				failHoldStop(t, f, h)
				f.offset.Store(int64(time.Minute))
				h.State = outcome
				f.holds.setLive(runID, nil)
				observeLaterHoldOutcome(t, f, db, h)
				checkPendingReleaseEnd(t, f, outcome, claimed)
			})
		}
	}
}

func claimEndingHold(t *testing.T, f *fixture) {
	t.Helper()
	if _, err := claimHold(t, f, holdWorker(), nil); err != nil {
		t.Fatal(err)
	}
}

func failHoldStop(t *testing.T, f *fixture, h model.LiveHold) {
	t.Helper()
	failure := errors.New("stop unavailable")
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { return failure }
	if err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "other", Reason: "try later"}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	page := participationPage(t, t.Context(), f)
	if len(page.Holds) != 1 || page.Holds[0].Reason != model.HoldReleasePendingReason || len(page.HoldEnds) != 0 {
		t.Fatal("expected a pending hold", page)
	}
}

func checkPendingReleaseEnd(t *testing.T, f *fixture, outcome string, claimed bool) {
	t.Helper()
	page := participationPage(t, t.Context(), f)
	view := readHoldRun(t, f)
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != outcome || view.Steps[0].AssistState != outcome {
		t.Errorf("expected %s in step and list: %q, %+v", outcome, view.Steps[0].AssistState, page.HoldEnds)
	}
	if claimed && len(page.HoldEnds) == 1 {
		checkPendingReleaseCycle(t, view.AssistCycles, page.HoldEnds[0])
	}
	checkPendingReleaseTotals(t, readHoldTotals(t, f), outcome)
}

func checkPendingReleaseCycle(t *testing.T, cycles []apicontract.AssistCycle, end model.HoldEnd) {
	t.Helper()
	if len(cycles) != 1 {
		t.Fatal("missing claimed cycle", cycles)
	}
	cycle := cycles[0]
	if cycle.Outcome != end.Outcome || cycle.Cause != end.Reason || cycle.FinishedAt == nil || !cycle.FinishedAt.Equal(end.At) {
		t.Errorf("cycle did not use the ending's outcome, reason and time: %+v, %+v", cycle, end)
	}
}

func checkPendingReleaseTotals(t *testing.T, stats model.AssistStatsCounts, outcome string) {
	t.Helper()
	if stats.ReleasedHolds != 0 {
		t.Error("unconfirmed release counted", stats.ReleaseReasons)
	}
	if outcome == "cancelled" && stats.CancelledWhileHeld != 1 {
		t.Error("cancellation count", stats.CancelledWhileHeld)
	}
	if outcome == "expired" {
		reasons := stats.ExpiredHoldReasons
		if stats.ExpiredHolds != 1 || len(reasons) != 1 || reasons[0] != (model.AssistReasonCount{Reason: "native deadline", Count: 1}) {
			t.Error("expiry count or clock", stats.ExpiredHolds, reasons)
		}
	}
}

func TestHoldEndingWithOptionalCounts(t *testing.T) {
	for _, mode := range []string{"receipt", "acknowledgement", "pending"} {
		t.Run(mode, func(t *testing.T) {
			f, db, h := endingFixture(t)
			claimEndingHold(t, f)
			want := "released"
			if mode == "receipt" {
				f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { f.holds.setLive(runID, nil); return nil }
				if err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "logs"}); err != nil {
					t.Fatal(err)
				}
			} else {
				failHoldStop(t, f, h)
				want = ""
				if mode == "acknowledgement" {
					acknowledgeWithoutReceipt(t, db, h)
					want = "released"
				}
			}
			checkStepWithOptionalCounts(t, f, want, false)
			fillHoldCountBudget(t, db)
			checkStepWithOptionalCounts(t, f, want, true)
			page := participationPage(t, t.Context(), f)
			if mode == "receipt" && (len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != want) {
				t.Fatal("optional counts changed the list receipt", page)
			}
		})
	}
}

func acknowledgeWithoutReceipt(t *testing.T, db *store.Store, h model.LiveHold) {
	t.Helper()
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Category: "other",
		Cycle: &stateport.AssistCycleChange{Operation: "abandon_ack", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
	if err := db.Assist(t.Context(), stateport.Action{Actor: "operator", Reason: "try later"}, q); err != nil {
		t.Fatal(err)
	}
}

func fillHoldCountBudget(t *testing.T, db service.HoldStore) {
	t.Helper()
	// A new actor for each row keeps the repeat scan from decoding every earlier row.
	for i := range stateport.AssistStatsRowCap {
		q := stateport.HoldRefusal{RunID: runID, Step: "test", Reason: "hold pod changed", NodeID: "test-node", PodUID: "test-pod", NativeUID: "uid", Generation: int64(i + 1)}
		if err := db.RefuseHold(t.Context(), stateport.Action{Actor: "reader-" + strconv.Itoa(i)}, q); err != nil {
			t.Fatal(err)
		}
	}
}

func checkStepWithOptionalCounts(t *testing.T, f *fixture, want string, omitted bool) {
	t.Helper()
	for _, after := range []int64{0, 1} {
		get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistAfter: after, AssistLimit: 1})
		view, err := execute(t.Context(), get, err)
		if err != nil || len(view.Steps) == 0 || (view.HoldCounts == nil) != omitted || len(view.AssistCycles) != 1-int(after) {
			t.Fatalf("unexpected page (after=%d, omitted=%t): %+v, %v", after, omitted, view, err)
		}
		if got := view.Steps[0].AssistState; (got == "released") != (want == "released") {
			t.Errorf("step page after %d with omitted=%t: release=%q, want %q", after, omitted, got, want)
		}
		if after == 0 {
			cycleWant := want
			if cycleWant == "" {
				cycleWant = "open"
			}
			if got := view.AssistCycles[0].Outcome; got != cycleWant {
				t.Errorf("cycle with omitted=%t: %q, want %q", omitted, got, cycleWant)
			}
		}
	}
}
