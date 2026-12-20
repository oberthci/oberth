package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestExplicitResumeBeforeFirstHoldObservation(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Assistance = model.AssistHistory{}
	f.store.native.SeedRun(r)
	f.holds.setLive(runID, nil)
	before := f.store.Calls()["Assist"]
	_, err = resumeLive(t, f, fixtureHold(runID))
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != "Hold is not confirmed yet." || p.Remedy() != "Wait for the hold: oberth run wait <run> --until held; then retry." {
		t.Fatalf("early resume denied the preparing hold: %v", err)
	}
	if f.store.Calls()["Assist"] != before {
		t.Fatal("unconfirmed hold accepted a resume")
	}
	f.holds.setLive(runID, []model.LiveHold{fixtureHold(runID)})
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	if out, err := resumeLive(t, f, fixtureHold(runID)); err != nil || out.Cycle != 1 {
		t.Fatal("confirmed hold did not permit explicit resume", out, err)
	}
}

func TestMissingHoldAfterCycleKeepsGoneGuidance(t *testing.T) {
	f := heldFixture(t)
	claimCurrentHold(t, f)
	f.holds.setLive(runID, nil)
	_, err := resumeLive(t, f, fixtureHold(runID))
	checkGoneHoldRefusal(t, err, "no active hold", model.HoldGoneRemedy)
}
