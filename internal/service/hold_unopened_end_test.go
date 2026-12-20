package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func unopenedHoldFixture(t *testing.T, backend string) (*fixture, model.LiveHold) {
	t.Helper()
	if backend == "sqlite" {
		f, _, h := observationHoldFixture(t)
		h.RemainingMS = 1200000
		f.holds.setLive(runID, []model.LiveHold{h})
		return f, h
	}
	return heldFixture(t), fixtureHold(runID)
}

func TestCancelUnopenedHoldDuringRelease(t *testing.T) {
	for _, backend := range []string{"sqlite", "fake"} {
		for _, offerFirst := range []bool{false, true} {
			mode := "before-offer"
			if offerFirst {
				mode = "after-offer"
			}
			t.Run(backend+"/"+mode, func(t *testing.T) { checkCancelUnopenedHoldDuringRelease(t, backend, offerFirst) })
		}
	}
}

func checkCancelUnopenedHoldDuringRelease(t *testing.T, backend string, offerFirst bool) {
	t.Helper()
	f, h := unopenedHoldFixture(t, backend)
	if offerFirst {
		observeEndingHold(t, f, h)
	}
	f.holds.Stop = func(ctx context.Context, _ stateport.Run, _ model.LiveHold) error {
		for range 2 {
			if err := cancelEndingRun(ctx, f); err != nil {
				t.Errorf("cancel while stopping: %v", err)
				return err
			}
		}
		f.holds.setLive(runID, nil)
		return nil
	}
	err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "logs"})
	requireCode(t, err, publicerr.Conflict)
	checkPendingReleaseEnd(t, f, "cancelled", false)
	if view := readHoldRun(t, f); view.HoldCounts == nil || view.HoldCounts.Opened != 0 || len(view.AssistCycles) != 0 {
		t.Fatal("cancellation registered an opening", view.HoldCounts, view.AssistCycles)
	}
}

func TestUnopenedHoldEndingWithOptionalCounts(t *testing.T) {
	for _, backend := range []string{"sqlite", "fake"} {
		for _, scenario := range []string{"released", "released-after-failed-resume", "cancelled", "expired"} {
			t.Run(backend+"/"+scenario, func(t *testing.T) { checkUnopenedHoldEndingAtCap(t, backend, scenario) })
		}
	}
}

func checkUnopenedHoldEndingAtCap(t *testing.T, backend, scenario string) {
	t.Helper()
	f, h := unopenedHoldFixture(t, backend)
	observeEndingHold(t, f, h)
	want, cycles := scenario, 0
	if scenario == "released-after-failed-resume" {
		want, cycles = "released", 1
		endHoldAction(t, f, h, "resumed")
		h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: "failed", ExitCode: 7}}
		h.Generation++
		f.offset.Add(int64(time.Minute))
		f.holds.setLive(runID, []model.LiveHold{h})
		observeEndingHold(t, f, h)
	}
	endUnopenedHold(t, f, h, want)
	checkUnopenedStepPage(t, f, want, unopenedStepPage{cycles: cycles})
	fillHoldCountBudget(t, f.c.HoldStore)
	checkUnopenedStepPage(t, f, want, unopenedStepPage{cycles: cycles, omitted: true})
	page := participationPage(t, t.Context(), f)
	if len(page.HoldEnds) != cycles+1 || page.HoldEnds[cycles].Generation != h.Generation || page.HoldEnds[cycles].Outcome != want {
		t.Fatal("unexpected list ending", page.HoldEnds)
	}
}

func endUnopenedHold(t *testing.T, f *fixture, h model.LiveHold, want string) {
	t.Helper()
	if want == "released" {
		f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { f.holds.setLive(runID, nil); return nil }
		if err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "logs"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	failHoldStop(t, f, h)
	f.offset.Add(int64(time.Minute))
	f.holds.setLive(runID, nil)
	if want == "expired" {
		h.State, h.ClockReason, h.Actionable = "expired", "native deadline", false
		observeEndingHold(t, f, h)
		return
	}
	if err := cancelEndingRun(t.Context(), f); err != nil {
		t.Fatal(err)
	}
}

func cancelEndingRun(ctx context.Context, f *fixture) error {
	r, err := f.c.Runs.Run(ctx, runID)
	if err != nil {
		return err
	}
	_, err = f.c.Runs.Cancel(ctx, stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
	return err
}

func observeEndingHold(t *testing.T, f *fixture, h model.LiveHold) {
	t.Helper()
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
}

type unopenedStepPage struct {
	cycles  int
	omitted bool
}

func checkUnopenedStepPage(t *testing.T, f *fixture, want string, page unopenedStepPage) {
	t.Helper()
	cycles, omitted := page.cycles, page.omitted
	for after := range cycles + 1 {
		call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistAfter: int64(after), AssistLimit: 1})
		view, err := execute(t.Context(), call, err)
		if err != nil || len(view.Steps) == 0 || (view.HoldCounts == nil) != omitted || len(view.AssistCycles) != cycles-after {
			t.Fatalf("unexpected page (after=%d, omitted=%t): %+v, %v", after, omitted, view, err)
		}
		if got := view.Steps[0].AssistState; got != want {
			t.Errorf("step ending (after=%d, omitted=%t): %q, want %q", after, omitted, got, want)
		}
		if len(view.AssistCycles) == 1 && view.AssistCycles[0].Outcome != "resumed, failed" {
			t.Error("later ending changed the earlier cycle", view.AssistCycles)
		}
	}
}

func TestStepHoldEndingAcrossJournalPages(t *testing.T) {
	for _, backend := range []string{"sqlite", "fake"} {
		t.Run(backend, func(t *testing.T) { checkStepHoldEndingAcrossJournalPages(t, backend) })
	}
}

func checkStepHoldEndingAcrossJournalPages(t *testing.T, backend string) {
	t.Helper()
	f, h := unopenedHoldFixture(t, backend)
	h.State, h.ClockReason, h.Actionable = "expired", "native deadline", false
	for range 32 {
		observeEndingHold(t, f, h)
		h.Generation++
	}
	f.offset.Add(int64(time.Minute))
	h.PodUID, h.State, h.Actionable, h.Generation = "replaced-pod", "held", true, 1
	f.holds.setLive(runID, []model.LiveHold{h})
	observeEndingHold(t, f, h)
	endHoldAction(t, f, h, "resumed")
	fillHoldCountBudget(t, f.c.HoldStore)
	requireCappedStepEnding(t, f, "resumed")

	h.Generation++
	f.offset.Add(int64(time.Minute))
	f.holds.setLive(runID, []model.LiveHold{h})
	observeEndingHold(t, f, h)
	endUnopenedHold(t, f, h, "released")
	requireCappedStepEnding(t, f, "released")
}

func requireCappedStepEnding(t *testing.T, f *fixture, want string) {
	t.Helper()
	view := readHoldRun(t, f)
	if got := view.Steps[0].AssistState; view.HoldCounts != nil || got != want {
		t.Fatalf("step ending %q, want %q with counts omitted (counts=%+v)", got, want, view.HoldCounts)
	}
}
