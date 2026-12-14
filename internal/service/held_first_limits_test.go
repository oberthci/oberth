package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldFirstTerminalSnapshotsStayTerminal(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, unavailable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/lookup-failure=%t", status, unavailable), func(t *testing.T) {
				checkHeldFirstTerminal(t, status, unavailable)
			})
		}
	}
}

func checkHeldFirstTerminal(t *testing.T, status stepmodel.RunStatus, unavailable bool) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = status, new(at())
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed}})
	if unavailable {
		f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			return nil, errors.New("observer unavailable")
		}
	}
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || get.Status != status || get.Held {
		t.Fatal("terminal detail changed", get, err)
	}
	for _, q := range []viewQuery{{}, {Held: true}} {
		page, err := f.s.RunList(t.Context(), caller(), q)
		if err != nil || len(page.Runs) != 1 || page.Runs[0].Status != status {
			t.Fatal("terminal list changed", page, err)
		}
	}
}

func TestHeldFirstLookupFailureNeedsExecutionEvidence(t *testing.T) {
	for _, native := range []stepmodel.StepStatus{stepmodel.StepPending, stepmodel.StepQueued, stepmodel.StepRunning} {
		t.Run(string(native), func(t *testing.T) {
			f := queuedHeldFixture(t, true)
			steps, err := f.store.native.Steps(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			steps[0].Status, steps[0].Attempts[0].Status = native, native
			f.store.native.SeedSteps(runID, steps)
			f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
				return nil, errors.New("observer unavailable")
			}
			get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil {
				t.Fatal(err)
			}
			checkLookupFailureStatus(t, get.RunSummary, native)
			for _, q := range []viewQuery{{}, {Held: true}} {
				page, err := f.s.RunList(t.Context(), caller(), q)
				if err != nil || len(page.Runs) != 1 {
					t.Fatal(page, err)
				}
				checkLookupFailureStatus(t, page.Runs[0].RunSummary, native)
			}
		})
	}
}

func checkLookupFailureStatus(t *testing.T, got stepmodel.RunSummary, native stepmodel.StepStatus) {
	t.Helper()
	wantRun, wantStep := stepmodel.RunQueued, native
	if native == stepmodel.StepRunning {
		wantRun, wantStep = stepmodel.RunRunning, stepmodel.StepUnknown
	}
	if got.Status != wantRun || got.DisplayReason != "hold state unknown" {
		t.Fatal("lookup manufactured execution", got)
	}
	if len(got.Steps) > 0 && got.Steps[0].Status != wantStep {
		t.Fatal("lookup changed released step state", got.Steps)
	}
}
