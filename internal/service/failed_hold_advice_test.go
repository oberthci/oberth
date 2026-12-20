package service_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestFailedAdviceRecoveredExpiredOffer(t *testing.T) {
	f, db, path, notice := realNoticeFixture(t)
	bindFailedAdviceRun(t, db, notice.RunID)
	if err := f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = reopenNoticeStore(t, f, path)
	f.requireExpiredHoldAdvice(t, db, model.LiveHold{HeldNotice: notice}, 0)
}

func TestFailedAdviceOpenedHoldWithoutIntervention(t *testing.T) {
	f, db, _, notice := realNoticeFixture(t)
	r := bindFailedAdviceRun(t, db, notice.RunID)
	h := model.LiveHold{HeldNotice: notice, State: "held"}
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	pickup := stateport.HoldAction{
		RunID: r.ID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle",
		HeldSince: h.HeldSince, TTLSeconds: h.SecondsAfterOpen, OpenBy: h.OpenBy,
		Cycle: &stateport.AssistCycleChange{Operation: "pickup", NativeUID: r.Origin.NativeUID(), Generation: h.Generation},
	}
	if err := db.Assist(t.Context(), stateport.Action{Actor: r.Origin.Actor}, pickup); err != nil {
		t.Fatal(err)
	}
	f.requireExpiredHoldAdvice(t, db, h, 1)
}

func bindFailedAdviceRun(t *testing.T, db *store.Store, id string) stateport.Run {
	t.Helper()
	r, err := db.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return contracttest.BindCycleRun(t, db, r)
}

func (f *fixture) requireExpiredHoldAdvice(t *testing.T, db *store.Store, h model.LiveHold, opened int) {
	t.Helper()
	h.State = "expired"
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	steps := []stepmodel.RunStep{{Path: h.Step, Status: stepmodel.StepFailed, StartedAt: new(at().Add(-time.Minute)), FinishedAt: new(at())}}
	if err := db.SaveProgress(t.Context(), h.RunID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: h.RunID, Status: stepmodel.RunFailed, NativePhase: new(stepmodel.NativeFailed)}); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: h.RunID})
	if err != nil {
		t.Fatal(err)
	}
	want := model.HoldCounts{Offered: 1, Opened: opened}
	var counts model.HoldCounts
	if got.HoldCounts != nil {
		counts = *got.HoldCounts
		counts.StepEnds = nil
	}
	if !reflect.DeepEqual(counts, want) || !strings.HasPrefix(got.Advisory, "Hold ended without a resume. ") {
		t.Fatalf("hold counts=%+v want=%+v, advice=%q", got.HoldCounts, want, got.Advisory)
	}
	if got.AssistanceExclusion.Reason == "" {
		t.Fatal("expiry lost its evidence exclusion")
	}
}
