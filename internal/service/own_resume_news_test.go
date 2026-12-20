package service_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

// A resume whose reply was lost told its caller nothing. The native receipt that
// proves it later is news, on the blocking wait and on the Task.
func TestHeldWaitReportsAnUnconfirmedOwnResume(t *testing.T) {
	for _, outcome := range []string{"passed", "failed"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkUnconfirmedOwnResume(t, outcome) })
		})
	}
}

func checkUnconfirmedOwnResume(t *testing.T, outcome string) {
	t.Helper()
	f, _, h := observationHoldFixture(t)
	if err := brokenResume(t, f, h, errors.New("dispatch reply lost")); err == nil {
		t.Fatal("lost dispatch reply reported success")
	}
	exit := 0
	if outcome == "failed" {
		exit = 7
	}
	h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: outcome, ExitCode: exit}}
	h.State = outcome
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	f.holds.setLive(runID, nil)
	args := apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}
	requireOneHoldEnd(t, heldWaitAnswer(t, f, args), "resumed, "+outcome)
	task := createObservation(t, f, "run_wait", args)
	requireOneHoldEnd(t, observationPayload[apicontract.WaitResult](t, readObservation(t, f, task.TaskID)), "resumed, "+outcome)
}

// A refused attempt leaves the hold open. The later resume belongs to whoever made it.
func TestHeldWaitReportsAnothersResumeAfterOwnRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _, h := observationHoldFixture(t)
		if err := brokenResume(t, f, h, errors.New("helper refused")); err == nil {
			t.Fatal("refused resume reported success")
		}
		f.offset.Add(int64(time.Minute))
		if err := resumeHoldAction(t.Context(), f, h, adminCaller()); err != nil {
			t.Fatal(err)
		}
		observeResult(t, f, h, "passed")
		requireOneHoldEnd(t, heldWaitAnswer(t, f, apicontract.RunWaitArgs{ID: runID, Until: "held", TimeoutS: 1}), "resumed, passed")
	})
}

func brokenResume(t *testing.T, f *fixture, h model.LiveHold, cause error) error {
	t.Helper()
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		if _, err := q.BeforeResume(ctx); err != nil {
			return err
		}
		if err := q.BeforeDispatch(ctx); err != nil {
			return err
		}
		return cause
	}
	call, err := f.s.PrepareRunResume(t.Context(), holdWorker(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation})
	_, err = execute(t.Context(), call, err)
	return err
}

func heldWaitAnswer(t *testing.T, f *fixture, args apicontract.RunWaitArgs) apicontract.WaitResult {
	t.Helper()
	call, err := f.s.PrepareRunWait(t.Context(), holdWorker(), args)
	out, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func requireOneHoldEnd(t *testing.T, out apicontract.WaitResult, want string) {
	t.Helper()
	if out.TimedOut || len(out.HoldEnds) != 1 || out.HoldEnds[0].Outcome != want {
		t.Fatalf("expected the wait to report %q: %+v", want, out)
	}
}
