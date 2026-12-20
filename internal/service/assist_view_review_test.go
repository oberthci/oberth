package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistRunGetUsesOneHeldObservation(t *testing.T) {
	for _, second := range []string{"held", "error", "unknown"} {
		t.Run(second, func(t *testing.T) {
			f, h := pickupReadFixture(t)
			claimCurrentHold(t, f)
			calls := 0
			f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
				calls++
				if calls > 1 && second == "error" {
					return nil, errors.New("second hold observation unavailable")
				}
				observed := h
				observed.AvailabilityUnknown = calls > 1 && second == "unknown"
				return []model.LiveHold{observed}, nil
			}
			for range 2 {
				calls = 0
				call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
				out, err := execute(t.Context(), call, err)
				if err != nil || len(out.Steps) != 2 || out.Steps[0].Status != stepmodel.StepHeld || out.Steps[0].AssistState != "opened" || out.Steps[0].AssistCount != 1 {
					t.Fatalf("verified held step lost its grey wrench: %+v, %v", out.Steps, err)
				}
				if calls != 1 {
					t.Fatalf("run get listed holds %d times; want exactly one", calls)
				}
			}
		})
	}
}
