package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func readPickup(t *testing.T, f *fixture, kind string) error {
	t.Helper()
	if kind == "list" {
		call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
		out, err := execute(t.Context(), call, err)
		if err == nil && len(out.Holds) != 1 {
			t.Fatal("hold read lost rows", out)
		}
		return err
	}
	call, err := f.s.PrepareRunLogs(t.Context(), workerCaller(), apicontract.RunLogsArgs{ID: runID, Step: "build"})
	out, err := execute(t.Context(), call, err)
	if err == nil && out.Content != "readable log" {
		t.Fatal("log read lost content", out)
	}
	return err
}

func pickupReadFixture(t *testing.T) (*fixture, model.LiveHold) {
	t.Helper()
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	f.logs.ReadFunc = func(context.Context, stateport.Run, apicontract.RunLogsArgs) (apicontract.LogResult, error) {
		return apicontract.LogResult{Content: "readable log", Selection: logcontract.Selector{Step: "build", StepSet: true}}, nil
	}
	return f, h
}

func TestPickupRepeatReadDoesNotWrite(t *testing.T) {
	for _, kind := range []string{"list", "log"} {
		for _, first := range []string{"pickup", "exec"} {
			t.Run(kind+"/"+first, func(t *testing.T) {
				checkPickupRepeatRead(t, kind, first)
			})
		}
	}
}

func TestPickupWriteFailureKeepsRead(t *testing.T) {
	for _, kind := range []string{"list", "log"} {
		for _, code := range []publicerr.Code{publicerr.Conflict, publicerr.Unavailable, publicerr.Forbidden} {
			t.Run(kind+"/"+string(code), func(t *testing.T) {
				checkPickupWriteFailure(t, kind, code)
			})
		}
	}
}

func TestPickupFinalAuthorizationRefusalRecordsNothing(t *testing.T) {
	for _, kind := range []string{"list", "log"} {
		for _, refusal := range []string{"revoked", "scope changed"} {
			t.Run(kind+"/"+refusal, func(t *testing.T) {
				checkPickupFinalRefusal(t, kind, refusal)
			})
		}
	}
}

func TestHoldUntouchedExpiryPollingDoesNotWrite(t *testing.T) {
	f, h := pickupReadFixture(t)
	h.State = "expired"
	for range 5 {
		if err := f.s.ReconcileHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
	}
	if f.store.Calls()["Assist"] != 0 {
		t.Fatal("untouched expiry opened a write", f.store.Calls())
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 0 || r.Origin.Assisted {
		t.Fatal(r, err)
	}
}

func TestAssistWrenchFinalAndLiveStates(t *testing.T) {
	for _, active := range []bool{false, true} {
		for _, status := range []stepmodel.StepStatus{stepmodel.StepPending, stepmodel.StepQueued, stepmodel.StepRunning, stepmodel.StepHeld, stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepSkipped, stepmodel.StepUnknown, "canceled", "lost"} {
			t.Run(fmt.Sprint(active, "/", status), func(t *testing.T) {
				f, h := pickupReadFixture(t)
				pickUpLog(t, f)
				h.State = "lost"
				f.holds.setLive(runID, []model.LiveHold{h})
				f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Status: status}})
				r, err := f.store.Run(t.Context(), runID)
				if err != nil {
					t.Fatal(err)
				}
				if !active {
					r.Status = stepmodel.RunCancelled
					f.store.native.SeedRun(r)
				}
				want := "gave-up"
				if status == stepmodel.StepPassed {
					want = "fixed"
				} else if active && (status == stepmodel.StepRunning || status == stepmodel.StepHeld) {
					want = "picked-up"
				}
				assistState(t, f, want)
			})
		}
	}
}

func checkPickupRepeatRead(t *testing.T, kind, first string) {
	t.Helper()
	f, _ := pickupReadFixture(t)
	if first == "exec" {
		call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "build", Argv: []string{"true"}})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	} else {
		pickUpLog(t, f)
	}
	// The first log inspection after an exec records a distinct looked action.
	if first == "exec" && kind == "log" {
		pickUpLog(t, f)
	}
	before := f.store.Calls()["Assist"]
	f.store.WriteError = errors.New("writer unavailable")
	for range 3 {
		if err := readPickup(t, f, kind); err != nil {
			t.Fatal(err)
		}
	}
	if f.store.Calls()["Assist"] != before {
		t.Fatal("repeat read took the write path", f.store.Calls())
	}
	select {
	case err := <-f.errors:
		t.Fatal("repeat read attempted a write", err)
	default:
	}
}

func checkPickupFinalRefusal(t *testing.T, kind, refusal string) {
	t.Helper()
	f, h := pickupReadFixture(t)
	revoke := func() {
		if refusal == "revoked" {
			delete(f.store.Actors, caller().Fingerprint)
		} else {
			a := caller()
			a.Scope = []string{"other"}
			f.store.Actors[a.Fingerprint] = a
		}
	}
	if kind == "list" {
		f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
			revoke()
			return []model.LiveHold{h}, nil
		}
	} else {
		read := f.logs.ReadFunc
		f.logs.ReadFunc = func(ctx context.Context, r stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
			revoke()
			return read(ctx, r, q)
		}
	}
	if err := readPickup(t, f, kind); err == nil {
		t.Fatal("final authorization refusal delivered read")
	}
	if f.store.Calls()["Assist"] != 0 {
		t.Fatal("refused read recorded pickup", f.store.Calls())
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Assistance.Count != 0 || r.Origin.Assisted {
		t.Fatal("refused read counted assistance", r, err)
	}
}

func checkPickupWriteFailure(t *testing.T, kind string, code publicerr.Code) {
	t.Helper()
	f, _ := pickupReadFixture(t)
	failure := publicerr.New(code, "pickup refused", "Try again.", nil)
	f.store.WriteError = failure
	if err := readPickup(t, f, kind); err != nil {
		t.Fatal("pickup write failed the read", err)
	}
	if kind == "list" {
		select {
		case err := <-f.errors:
			t.Fatal("passive list attempted pickup", err)
		default:
		}
		assistState(t, f, "")
		return
	}
	select {
	case err := <-f.errors:
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
	default:
		t.Fatal("pickup write error was not logged")
	}
	assistState(t, f, "")
}
