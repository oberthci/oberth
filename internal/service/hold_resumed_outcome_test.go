package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

type resumedOutcome struct {
	end, reason    string
	passed, failed int
}

// A resume writes no end. Each resumed hold gets exactly one when its result is
// known or known to be lost, whatever the way, also over a server restart.
func TestResumedHoldEndsOnceWithItsOutcome(t *testing.T) {
	for state, want := range map[string]resumedOutcome{
		"passed":      {end: "resumed, passed", passed: 1},
		"failed":      {end: "resumed, failed", failed: 1},
		"lost":        {end: "resumed"},
		"pod-gone":    {end: "failed", reason: stepmodel.HoldLossPodGone},
		"saved-pass":  {end: "resumed, passed", passed: 1},
		"unknown":     {end: "resumed"},
		"expired":     {end: "expired", reason: "native deadline"},
		"replaced":    {end: "resumed"},
		"cancelled":   {end: "cancelled"},
		"finished":    {end: "resumed"},
		"receiptless": {end: "resumed"},
	} {
		t.Run(state, func(t *testing.T) { checkResumedOutcome(t, state, want) })
	}
}

func checkResumedOutcome(t *testing.T, state string, want resumedOutcome) {
	t.Helper()
	f, db, h := endingFixture(t)
	endHoldAction(t, f, h, "resumed")
	requireResumeUnended(t, f)
	f.restart(t)
	requireResumeUnended(t, f)
	h.State = state
	for range 2 {
		observeHoldOutcome(t, f, db, h)
		f.restart(t)
	}
	page := participationPage(t, t.Context(), f)
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Generation != h.Generation || page.HoldEnds[0].PodUID != h.PodUID {
		t.Fatal("the resumed hold needs exactly one end", page.HoldEnds)
	}
	end := page.HoldEnds[0]
	if end.Outcome != want.end || end.Reason != want.reason {
		t.Errorf("end = %q (%q), want %q (%q)", end.Outcome, end.Reason, want.end, want.reason)
	}
	checkHoldEndEventWord(t, f, h.Generation, want.end)
	view, stats := readHoldRun(t, f), readHoldTotals(t, f)
	if view.Steps[0].AssistState != want.end || view.AssistCycles[0].Outcome != want.end {
		t.Error("step and cycle disagree with the end", view.Steps[0].AssistState, view.AssistCycles[0].Outcome)
	}
	got := [6]int{stats.HoldsResumed, stats.HoldsPassed, stats.HoldsFailed, stats.ExpiredHolds, stats.CancelledWhileHeld, stats.ReleasedHolds}
	if got != [6]int{1, want.passed, want.failed, 0, 0, 0} {
		t.Error("resume totals changed", stats)
	}
}

// Between resume and result nothing ended, and nothing is offered again.
func requireResumeUnended(t *testing.T, f *fixture) {
	t.Helper()
	page := participationPage(t, t.Context(), f)
	if len(page.HoldEnds) != 0 || len(page.Holds) != 0 {
		t.Fatal("a running resume ended or offered its hold", page)
	}
	if view := readHoldRun(t, f); view.Steps[0].AssistState != "resumed" || view.AssistCycles[0].Outcome != "resumed" {
		t.Fatal("a running resume lost its state", view.Steps[0].AssistState, view.AssistCycles[0].Outcome)
	}
}

// observeHoldOutcome reports h.State as what Argo or the operator saw last.
func observeHoldOutcome(t *testing.T, f *fixture, db *store.Store, h model.LiveHold) {
	t.Helper()
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	switch h.State {
	case "cancelled":
		_, err = db.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: runID, Revision: r.Revision})
	case "finished":
		if r.FinishedAt == nil {
			err = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed})
		}
	default:
		err = f.s.ObserveHold(t.Context(), nativeOutcomeObservation(h, r.Origin.NativeUID(), h.State))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func nativeOutcomeObservation(h model.LiveHold, nativeUID, state string) model.LiveHold {
	h.State, h.Actionable = state, false
	switch state {
	case "passed", "failed":
		result := model.HoldResult{Generation: h.Generation, OperationID: "cycle-1", Outcome: state}
		if state == "failed" {
			result.ExitCode = 7
		}
		h.Results = []model.HoldResult{result}
	case "lost":
		h.PodUID, h.Generation = "", 0
	case "pod-gone", "saved-pass":
		h.State, h.NativeUID, h.LossCause = "lost", nativeUID, stepmodel.HoldLossPodGone
		if state == "saved-pass" {
			h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: "passed"}}
		}
	case "expired":
		h.ClockReason = "native deadline"
	case "replaced":
		h.State, h.PodUID, h.Actionable = "held", "next-pod", true
	case "receiptless":
		h.State, h.Generation, h.Actionable = "held", h.Generation+1, true
	}
	return h
}

// Before this release a resume wrote its end at once. Such an end stays the only
// one, and its result still comes from the cycle.
func TestResumedEndWrittenAtDispatchStaysSingle(t *testing.T) {
	f, db, h := endingFixture(t)
	endHoldAction(t, f, h, "resumed")
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(model.HoldEnd{HeldNotice: h.HeldNotice, At: at(), Outcome: "resumed"})
	if err := db.RecordEvents(t.Context(), []stateport.EventWrite{{Event: model.AgentEvent{Kind: "run.hold_ended", RunID: r.ID, Repo: r.Repo, Data: body}, Dedupe: h.EndEventKey()}}); err != nil {
		t.Fatal(err)
	}
	observeResult(t, f, h, "passed")
	page := participationPage(t, t.Context(), f)
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Outcome != "resumed, passed" {
		t.Fatal("an early end was doubled or kept without its result", page.HoldEnds)
	}
}
