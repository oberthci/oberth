package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldViewReleaseGuidanceAndExplicitRetry(t *testing.T) {
	for _, pickup := range []bool{false, true} {
		t.Run(map[bool]string{false: "untouched", true: "opened"}[pickup], func(t *testing.T) { checkHoldViewReleaseRetry(t, pickup) })
	}
}

func checkHoldViewReleaseRetry(t *testing.T, pickup bool) {
	t.Helper()
	f := heldFixture(t)
	if pickup {
		claimCurrentHold(t, f)
	}
	failure := errors.New("helper unavailable")
	calls := 0
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		calls++
		if calls == 1 {
			return failure
		}
		return nil
	}
	if err := repeatReleasedAction(t, f, "abandon"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
		t.Fatal("pending/completed release dispatched resume")
		return nil
	}
	checkHoldReleaseGuidance(t, f, "hold release pending", "Retry run_hold_release for this step to finish releasing the hold.")
	if pickup {
		assertAssistListAndPage(t, f, "", "open")
	}
	checkReleaseActionRefusals(t, f, "pending", []string{"exec", "resume"})
	if calls != 1 {
		t.Fatal("a read or action retried release", calls)
	}
	if err := repeatReleasedAction(t, f, "abandon"); err != nil || calls != 2 {
		t.Fatal("explicit retry failed", calls, err)
	}
	checkHoldReleaseGuidance(t, f, model.HoldReleasedReason, "List holds again before choosing another action.")
	if pickup {
		assertAssistListAndPage(t, f, "held, claimed by worker, released without a patch", stepmodel.HoldReleased)
	}
	checkReleaseActionRefusals(t, f, "released", []string{"exec", "resume", "abandon"})
	if calls != 2 {
		t.Fatal("completion redispatched release", calls)
	}
}

func checkHoldReleaseGuidance(t *testing.T, f *fixture, reason, remedy string) {
	t.Helper()
	status := stepmodel.StepRunning
	if reason == model.HoldReleasePendingReason {
		status = stepmodel.StepHeld
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	checkReleaseListGuidance(t, page, reason, remedy)
	view, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: 0, Limit: 1})
	if err != nil || view.DisplayReason != reason || view.Steps[0].DisplayReason != reason || view.Steps[0].Status != status {
		t.Fatal("release view lost guidance", view, err)
	}
}

func TestReleasedStepHistoryDoesNotMaskLiveGeneration(t *testing.T) {
	f := heldFixture(t)
	claimCurrentHold(t, f)
	if err := repeatReleasedAction(t, f, "abandon"); err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(runID)
	h.Generation++
	f.holds.setLive(runID, []model.LiveHold{h})
	checkLiveAndEndedGenerations(t, f, h.Generation)
	dispatched := false
	f.holds.Execute = func(_ context.Context, _ stateport.Run, got model.LiveHold, _ apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		dispatched = got.Generation == h.Generation && got.PodUID == h.PodUID
		return apicontract.ExecResult{}, nil
	}
	if err := repeatReleasedAction(t, f, "exec"); err != nil || !dispatched {
		t.Fatal("old completion masked a new live generation", dispatched, err)
	}
}

func checkReleaseActionRefusals(t *testing.T, f *fixture, state string, actions []string) {
	t.Helper()
	want := publicerr.Classify(stateport.CheckHoldRelease(state))
	for _, action := range actions {
		got := publicerr.Classify(repeatReleasedAction(t, f, action))
		if got.Code() != want.Code() || got.Reason() != want.Reason() || got.Remedy() != want.Remedy() {
			t.Fatal("action lost recorded release guidance", action, got)
		}
	}
}

func checkReleaseListGuidance(t *testing.T, page apicontract.HoldPage, reason, remedy string) {
	t.Helper()
	if reason == model.HoldReleasedReason {
		if len(page.Holds) != 0 {
			t.Fatal("released hold remained listed", page)
		}
	} else if len(page.Holds) != 1 || page.Holds[0].Actionable || page.Holds[0].Reason != reason || page.Holds[0].Remedy != remedy {
		t.Fatal("release readiness lost guidance", page)
	}
}

func checkLiveAndEndedGenerations(t *testing.T, f *fixture, generation int64) {
	t.Helper()
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Holds) != 1 || page.Holds[0].Generation != generation {
		t.Fatal("live generation lost", page)
	}
	if len(page.HoldEnds) != 1 || page.HoldEnds[0].Generation != generation-1 {
		t.Fatal("ended generation lost", page)
	}
}
