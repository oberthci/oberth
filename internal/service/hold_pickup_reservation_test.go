package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPickupAfterUndispatchedResume(t *testing.T) {
	for _, writeFails := range []bool{false, true} {
		t.Run(map[bool]string{false: "claim", true: "write failure"}[writeFails], func(t *testing.T) {
			checkPickupAfterUndispatchedResume(t, writeFails)
		})
	}
}

func checkPickupAfterUndispatchedResume(t *testing.T, writeFails bool) {
	t.Helper()
	f, before := undispatchedResumeFixture(t)
	pickups := 0
	holds := f.c.Holds.(ports.HoldExecFuncs)
	holds.PickupFunc = func(context.Context, stateport.Run, model.LiveHold, *int64) (time.Time, error) {
		pickups++
		return time.Time{}, nil
	}
	f.c.Holds = holds
	f.restart(t)
	if writeFails {
		f.store.WriteError = errors.New("pickup write unavailable")
	}
	_, err := claimHold(t, f, workerCaller(), nil)
	if (err != nil) != writeFails {
		t.Fatal("claim returned an unexpected result", err)
	}
	after := mustFixtureRun(t, f)
	if writeFails {
		if pickups != 0 || after.Assistance.Cycles[0].Actor != "" || after.Assistance.Count != 0 {
			t.Fatal("native pickup preceded actor persistence", pickups, after.Assistance)
		}
		return
	}
	if pickups != 1 || after.Assistance.Cycles[0].Actor != caller().Identity || after.Assistance.Count != 1 {
		t.Fatal("pickup did not claim the reservation", pickups, after.Assistance)
	}
	assertReservationPickupRepeat(t, f, before)
}

func assertReservationPickupRepeat(t *testing.T, f *fixture, before stateport.Run) {
	t.Helper()
	writes := f.store.Calls()["Assist"]
	f.restart(t)
	if err := readPickup(t, f, "log"); err != nil {
		t.Fatal(err)
	}
	after := mustFixtureRun(t, f)
	if len(after.Assistance.Cycles) != 1 || after.Assistance.Cycles[0].Sequence != before.Assistance.Cycles[0].Sequence || after.Assistance.Cycles[0].StartedAt != before.Assistance.Cycles[0].StartedAt {
		t.Fatal("pickup replaced its reserved generation", after.Assistance)
	}
	if after.Assistance.Cycles[0].Actor != caller().Identity || after.Assistance.Count != 1 || f.store.Calls()["Assist"] != writes {
		t.Fatal("repeat read changed its attributed pickup", after.Assistance)
	}
}

func undispatchedResumeFixture(t *testing.T) (*fixture, stateport.Run) {
	t.Helper()
	f, h := pickupReadFixture(t)
	failure := errors.New("native transport unavailable")
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		return failure
	}
	if _, err := resumeLive(t, f, h); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	before := mustFixtureRun(t, f)
	if len(before.Assistance.Cycles) != 1 || before.Assistance.Cycles[0].Actor != "" || before.Assistance.Count != 0 {
		t.Fatal("resume did not leave an unclaimed reservation", before.Assistance)
	}
	return f, before
}
