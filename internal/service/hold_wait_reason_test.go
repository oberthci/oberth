package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldWaitReasonFollowsCurrentPickup(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.RemainingMS = 3 * 60 * 1000
	f.holds.setLive(runID, []model.LiveHold{h})
	check := func(want string) {
		t.Helper()
		run, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil || run.Steps[0].DisplayReason != want {
			t.Fatalf("step reason = %+v, %v; want %q", run.Steps, err, want)
		}
		call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
		page, err := execute(t.Context(), call, err)
		holdReason := want
		if want == "held for a fix" {
			holdReason = ""
		}
		if err != nil || len(page.Holds) != 1 || page.Holds[0].Reason != holdReason {
			t.Fatalf("hold reason = %+v, %v; want %q", page, err, want)
		}
	}
	check("held; not opened yet, 3 min left")
	h.RemainingMS = 58_001
	f.holds.setLive(runID, []model.LiveHold{h})
	check("held; not opened yet, 59 sec left")
	openFixtureCycle(t, f, runID)
	check("held for a fix")
	h.Generation++
	f.holds.setLive(runID, []model.LiveHold{h})
	check("held; not opened yet, 59 sec left")
	f.holds.setLive(runID, nil)
	run, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || run.Steps[0].DisplayReason != "" {
		t.Fatal("ended hold changed native reason", run.Steps, err)
	}
}

func TestHoldWaitReasonUnclaimedReservation(t *testing.T) {
	f, _ := undispatchedResumeFixture(t)
	run, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || run.Steps[0].DisplayReason != "held; not opened yet, 20 min left" {
		t.Fatal("an unclaimed reservation hid the wait", run.Steps, err)
	}
	if err := readPickup(t, f, "log"); err != nil {
		t.Fatal(err)
	}
	run, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || run.Steps[0].DisplayReason != "held; not opened yet, 20 min left" {
		t.Fatal("reading logs opened the reserved hold", run.Steps, err)
	}
	claimCurrentHold(t, f)
	run, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || run.Steps[0].DisplayReason != "held for a fix" {
		t.Fatal("agent opening did not end the wait", run.Steps, err)
	}
}
