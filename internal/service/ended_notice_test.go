package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestDirectEndedGenerationStaysAcknowledgedWithStaleNativeSnapshot(t *testing.T) {
	for _, outcome := range []string{"released", "resumed, failed", "expired"} {
		t.Run(outcome, func(t *testing.T) { synctest.Test(t, func(t *testing.T) { checkStaleEndedGeneration(t, outcome) }) })
	}
}

func checkStaleEndedGeneration(t *testing.T, outcome string) {
	t.Helper()
	f, _, h := observationHoldFixture(t)
	q := receiveHoldActionEnd(t, f, h, outcome)
	call, err := f.s.PrepareRunWait(t.Context(), holdWorker(), q)
	replay, err := execute(t.Context(), call, err)
	if err != nil || !replay.TimedOut || len(replay.HeldNotices) != 0 || len(replay.HoldEnds) != 0 {
		t.Fatal("ended generation reoffered", replay, err)
	}
	next := h
	next.Generation++
	f.holds.setLive(runID, []model.LiveHold{h, next})
	call, err = f.s.PrepareRunWait(t.Context(), holdWorker(), q)
	fresh, err := execute(t.Context(), call, err)
	if err != nil || fresh.TimedOut || len(fresh.HeldNotices) != 1 || fresh.HeldNotices[0].Generation != next.Generation {
		t.Fatal("new generation hidden", fresh, err)
	}
}

func receiveHoldActionEnd(t *testing.T, f *fixture, h model.LiveHold, outcome string) apicontract.RunWaitArgs {
	t.Helper()
	q := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
	call, err := f.s.PrepareRunWait(t.Context(), holdWorker(), q)
	first, err := execute(t.Context(), call, err)
	if err != nil || len(first.HeldNotices) != 1 {
		t.Fatal(first, err)
	}
	q.AfterHolds, q.HoldEndCursor = first.AfterHolds, first.HoldEndCursor
	call, err = f.s.PrepareRunWait(t.Context(), holdWorker(), q)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan waitOutcome, 1)
	go func() { out, err := call(t.Context()); done <- waitOutcome{out, err} }()
	synctest.Wait()
	if len(done) != 0 {
		t.Fatal("continuation returned before action")
	}
	endHoldForWatcher(t, f, h, outcome)
	ended := <-done
	if ended.err != nil || len(ended.result.HoldEnds) != 1 || len(ended.result.HeldNotices) != 0 {
		t.Fatal(ended)
	}
	q.AfterHolds, q.HoldEndCursor = ended.result.AfterHolds, ended.result.HoldEndCursor
	return q
}

func TestTaskNeverOffersAnEndedGeneration(t *testing.T) {
	for _, outcome := range []string{"released", "resumed, failed", "expired"} {
		t.Run(outcome, func(t *testing.T) {
			f, _, h := observationHoldFixture(t)
			first := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
			endHoldForWatcher(t, f, h, outcome)
			result := observationPayload[apicontract.WaitResult](t, readObservation(t, f, first.TaskID))
			if len(result.HeldNotices) != 0 || len(result.HoldEnds) != 1 {
				t.Fatal("ended journal/saved/native notice returned", result)
			}
			next := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: first.TaskID, TimeoutS: 1})
			if got := readObservation(t, f, next.TaskID); got.Status != "working" {
				t.Fatal("ended generation woke successor", got)
			}
			f.offset.Store(int64(2 * time.Second))
			timeout := observationPayload[apicontract.WaitResult](t, readObservation(t, f, next.TaskID))
			if !timeout.TimedOut || len(timeout.HeldNotices) != 0 || len(timeout.HoldEnds) != 0 {
				t.Fatal(timeout)
			}
			fresh := h
			fresh.Generation++
			f.holds.setLive(runID, []model.LiveHold{h, fresh})
			newer := createObservation(t, f, "run_wait", apicontract.RunWaitArgs{ID: runID, Until: "held", AfterTask: next.TaskID})
			newResult := observationPayload[apicontract.WaitResult](t, readObservation(t, f, newer.TaskID))
			if len(newResult.HeldNotices) != 1 || newResult.HeldNotices[0].Generation != fresh.Generation {
				t.Fatal("new Task generation hidden", newResult)
			}

		})
	}
}

func TestEndRecordedDuringSnapshotCannotAlsoBeLive(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	events := f.c.Events
	pending := true
	f.c.Events = eventHook{EventStore: events, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
		if pending && q.Limit == 32 && len(q.Kinds) == 1 && q.Kinds[0] == model.EventRunHoldEnded {
			pending = false
			h.State, h.Actionable = "expired", false
			if err := f.s.ObserveHold(ctx, h); err != nil {
				return model.EventPage{}, err
			}
		}
		return events.Events(ctx, q)
	}}
	f.restart(t)
	call, err := f.s.PrepareRunWait(t.Context(), holdWorker(), apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.HoldEnds) != 1 || len(out.HeldNotices) != 0 {
		t.Fatal("same generation returned live and ended", out, err)
	}
}

func TestOwnResumeDuringSnapshotCannotBeLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := observationHoldFixture(t)
		events := f.c.Events
		pending := true
		f.c.Events = eventHook{EventStore: events, read: func(ctx context.Context, q stateport.EventFilter) (model.EventPage, error) {
			if pending && q.Limit == 32 && len(q.Kinds) == 1 && q.Kinds[0] == model.EventRunHoldEnded {
				pending = false
				if err := resumeHoldAction(ctx, f, h, holdWorker()); err != nil {
					return model.EventPage{}, err
				}
			}
			return events.Events(ctx, q)
		}}
		f.restart(t)
		call, err := f.s.PrepareRunWait(t.Context(), holdWorker(), apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1})
		out, err := execute(t.Context(), call, err)
		if pending || err != nil || !out.TimedOut || out.HasHoldNotice() {
			t.Fatal("receipt raced the live hold snapshot", out, err)
		}
	})
}
