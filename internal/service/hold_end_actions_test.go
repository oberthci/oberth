package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldEndActionsNotifyEventAndTaskWatchers(t *testing.T) {
	for _, outcome := range []string{"released", "resumed, passed", "expired"} {
		t.Run(outcome, func(t *testing.T) { checkHoldEndAction(t, outcome) })
	}
}

func checkHoldEndAction(t *testing.T, outcome string) {
	t.Helper()
	f, db, h := observationHoldFixture(t)
	h.RemainingMS, h.OpenBy = 1200000, at().Add(20*time.Minute)
	f.holds.setLive(runID, []model.LiveHold{h})
	c := holdWorker()
	claim, err := f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation, ExpectS: new(int64(60))})
	if _, err = execute(t.Context(), claim, err); err != nil {
		t.Fatal(err)
	}
	first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held"})
	requireObservationHold(t, readObservation(t, f, first.TaskID), h.HeldNotice)
	next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: first.TaskID})
	standing := createObservation(t, f, "events_wait", apicontract.EventsWaitArgs{RunIDs: []string{runID}, Kinds: []string{string(model.EventRunHoldEnded)}})
	f.offset.Store(int64(2 * time.Minute))
	endHoldForWatcher(t, f, h, outcome)
	f.holds.setLive(runID, nil)
	out := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID))
	if len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != outcome || len(out.HoldEnds[0].Participants) == 0 {
		t.Fatal(out)
	}
	assertHoldActionTimes(t, out.HoldEnds[0], f.c.Now())
	assertHoldEndEvent(t, observationPayload[apicontract.EventResult](t, readObservation(t, f, standing.TaskID)), outcome)
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-24 * time.Hour), Until: f.c.Now().Add(time.Hour), Repositories: []string{repository}})
	if err != nil || stats.Totals.HoldClaims != 1 || stats.Totals.HoldsEndedOverExpected != 1 {
		t.Fatal(stats, err)
	}
}

func endHoldForWatcher(t *testing.T, f *fixture, h model.LiveHold, outcome string) {
	t.Helper()
	if result, ok := strings.CutPrefix(outcome, "resumed, "); ok {
		if err := resumeHoldAction(t.Context(), f, h, adminCaller()); err != nil {
			t.Fatal(err)
		}
		observeResult(t, f, h, result)
		return
	}
	endHoldAction(t, f, h, outcome)
}

func endHoldAction(t *testing.T, f *fixture, h model.LiveHold, outcome string) {
	t.Helper()
	if outcome == "expired" {
		h.State = "expired"
		h.Actionable = false
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		return
	}
	if outcome == "released" {
		if err := repeatReleasedAction(t, f, "abandon"); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := resumeHoldAction(t.Context(), f, h, holdWorker()); err != nil {
		t.Fatal(err)
	}
	if result, ok := strings.CutPrefix(outcome, "resumed, "); ok {
		observeResult(t, f, h, result)
	}
}

func resumeHoldAction(ctx context.Context, f *fixture, h model.LiveHold, c apicontract.Caller) error {
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		if err := q.BeforeDispatch(ctx); err != nil {
			return err
		}
		f.holds.rerun(h)
		return nil
	}
	call, err := f.s.PrepareRunResume(ctx, c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	_, err = execute(ctx, call, err)
	return err
}

func TestUnknownResumeDispatchDoesNotAnnounceHoldEnd(t *testing.T) {
	f := heldFixture(t)
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		if err := q.BeforeDispatch(ctx); err != nil {
			return err
		}
		return errors.New("dispatch reply lost")
	}
	if err := repeatReleasedAction(t, f, "resume"); err == nil {
		t.Fatal("unknown dispatch reported success")
	}
	page, err := f.store.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 20, InitialHistory: true})
	if err != nil || len(page.Events) != 0 {
		t.Fatal("intent announced an unobserved hold end", page, err)
	}
}

func TestPodLossAfterResumeNamesItsCause(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	if err := resumeHoldAction(t.Context(), f, h, holdWorker()); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	h.NativeUID, h.State, h.LossCause = r.Origin.NativeUID(), "lost", stepmodel.HoldLossPodGone
	if err = f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	out := readSiblingWait(t, f, adminCaller(), apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
	if len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != "failed" || out.HoldEnds[0].Reason != stepmodel.HoldLossPodGone {
		t.Fatal("the resumed step's loss has no cause", out.HoldEnds)
	}
}

func assertHoldEndEvent(t *testing.T, page apicontract.EventResult, outcome string) {
	t.Helper()

	if len(page.Events) != 1 || page.Events[0].Kind != string(model.EventRunHoldEnded) {
		t.Fatal(page)
	}
	var end model.HoldEnd
	if err := json.Unmarshal(page.Events[0].Data, &end); err != nil || end.Outcome != outcome || end.Step != "build" {
		t.Fatal(end, err)
	}
	if outcome == "released" && (end.Category != "other" || end.Reason != "source change") {
		t.Fatal(end)
	}
}

func assertHoldActionTimes(t *testing.T, end model.HoldEnd, now time.Time) {
	t.Helper()
	for _, p := range end.Participants {
		if p.Label == "lane" && !p.Actions["claimed"].Equal(at()) {
			t.Fatal("claim first time lost", p)
		}
	}
	if action, _, _ := strings.Cut(end.Outcome, ","); action == "released" || action == "resumed" {
		found := false
		for _, p := range end.Participants {
			found = found || p.Actions[action].Equal(now)
		}
		if !found {
			t.Fatal("ending action lost", end)
		}
	}
}
