package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldReleaseRetryClosesPickupAfterIntent(t *testing.T) {
	f, _ := pickupReadFixture(t)
	calls := 0
	failure := errors.New("helper unavailable")
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		calls++
		if calls == 1 {
			return failure
		}
		f.holds.setLive(runID, nil)
		return nil
	}
	claimCurrentHold(t, f)
	q := apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "infra"}
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := readPickup(t, f, "log"); err != nil {
		t.Fatal(err)
	}
	call, err = f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Outcome != "abandoned" {
		t.Fatal("release retry left the pickup cycle open", r.Assistance, err)
	}
}
