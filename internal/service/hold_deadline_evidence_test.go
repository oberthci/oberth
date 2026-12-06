package service_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldDeadlineAfterHeldNoticeRealStore(t *testing.T) {
	f, db, before := deadlineAfterNoticeFixture(t)
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Holds) != 0 {
		t.Fatal("observed hold became a false deadline refusal", page, err)
	}
	assertObservedHoldStats(t, db, before)
	after, err := db.Run(t.Context(), runID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("diagnostics changed run", after, err)
	}
}

func assertObservedHoldStats(t *testing.T, db *store.Store, before stateport.Run) {
	t.Helper()
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: before.CreatedAt.Add(-time.Hour), Until: before.CreatedAt.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatal(err)
	}
	var fresh model.AssistStats
	if err = json.Unmarshal(raw, &fresh); err != nil {
		t.Fatal(err)
	}
	c := fresh.Totals
	if c.HoldsNotOffered != 0 || len(c.NotOfferedReasons) != 0 || c.HoldsOffered != 0 || c.FailedStepsWithoutRecordedHold != 1 || !reflect.DeepEqual(c.UnrecordedHoldReasons, []model.AssistReasonCount{{Reason: "hold observed without cycle", Count: 1}}) {
		t.Fatal("held event lost precedence to deadline", string(raw))
	}
}

func deadlineAfterNoticeFixture(t *testing.T) (*fixture, *store.Store, stateport.Run) {
	t.Helper()
	f, db, _, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	step := stepmodel.RunStep{Path: h.Step, Status: stepmodel.StepFailed, DisplayReason: "step timed out", FailureClass: stepmodel.FailureDeadline}
	if err := db.SaveProgress(t.Context(), runID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		t.Fatal(err)
	}
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: runID, Revision: r.Revision, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	before, err := db.Run(t.Context(), runID)
	if err != nil || len(before.Assistance.Cycles) != 0 || before.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: h.Step}) {
		t.Fatal("fixture lost held evidence", before, err)
	}
	return f, db, before
}
