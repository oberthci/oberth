package service_test

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldViewAfterReleaseUsesCurrentCycleAndPhase(t *testing.T) {
	for _, phase := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed, stepmodel.RunPassed, stepmodel.RunCancelled} {
		t.Run(string(phase), func(t *testing.T) {
			checkReleasedHoldView(t, phase)
		})
	}
}

func checkReleasedHoldView(t *testing.T, phase stepmodel.RunStatus) {
	t.Helper()
	f := heldFixture(t)
	claimCurrentHold(t, f)
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = phase
	f.store.native.SeedRun(r)
	// Both the native step and the cached helper still report running/held.
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	checkClosedHoldView(t, got)
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: true})
	if err != nil || len(page.Runs) != 1 || page.Runs[0].DisplayReason == "held for a fix" {
		t.Fatal("held-filter summary ignored phase or cycle", page, err)
	}
	stored, err := f.store.Run(t.Context(), runID)
	if err != nil || stored.Origin.AssistanceExclusion.Reason != model.AssistanceHeld {
		t.Fatal("display changed frozen evidence", stored, err)
	}
}

func checkClosedHoldView(t *testing.T, got apicontract.RunRecord) {
	t.Helper()
	if got.DisplayReason == "held for a fix" || got.Steps[0].Status == stepmodel.StepHeld || got.Steps[0].Attempts[0].Status == stepmodel.StepHeld || got.AssistanceExclusion.Reason != model.AssistanceHeld || got.Steps[0].AssistState != "released" {
		t.Fatal("closed cycle still displayed as held", got)
	}
}

func TestHoldViewNewGenerationIsIndependentOfClosedCycle(t *testing.T) {
	f := heldFixture(t)
	claimCurrentHold(t, f)
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(runID)
	h.Generation++
	f.holds.setLive(runID, []model.LiveHold{h})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || got.DisplayReason != "held for a fix" || got.Steps[0].Status != stepmodel.StepHeld || got.AssistanceExclusion.Reason != model.AssistanceHeld {
		t.Fatal("old cycle hid new generation", got, err)
	}
}

func TestSecondHoldActionNamesClosedCycle(t *testing.T) {
	for _, phase := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed} {
		for _, cached := range []bool{false, true} {
			t.Run(string(phase)+"/cached="+fmt.Sprint(cached), func(t *testing.T) {
				checkSecondHoldAction(t, phase, cached)
			})
		}
	}
}

func checkSecondHoldAction(t *testing.T, phase stepmodel.RunStatus, cached bool) {
	t.Helper()
	f := heldFixture(t)
	claimCurrentHold(t, f)
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = phase
	f.store.native.SeedRun(r)
	if !cached {
		f.holds.setLive(runID, nil)
	}
	inspect, e := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "build", Argv: []string{"true"}})
	_, execErr := execute(t.Context(), inspect, e)
	resume, e := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: fixtureHold(runID).PodUID, HoldGeneration: 1})
	_, resumeErr := execute(t.Context(), resume, e)
	abandon, e := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
	_, abandonErr := execute(t.Context(), abandon, e)
	for i, err := range []error{execErr, resumeErr, abandonErr} {
		wantReason, wantRemedy := model.HoldReleasedReason, "List holds again before choosing another action."
		if i == 1 && phase == stepmodel.RunFailed {
			wantReason, wantRemedy = "failed run needs terminal resume", "Use the fix commit; omit step, from_step, pod UID, generation and note."
		}
		p := publicerr.Classify(err)
		if err == nil || p.Reason() != wantReason || p.Remedy() != wantRemedy || len(p.Reason()) > 40 {
			t.Fatal("second action lost closed-cycle cause", err)
		}
	}
}

func TestHoldViewClosedCycleDoesNotBorrowSiblingHold(t *testing.T) {
	for _, offset := range []int{0, 1} {
		t.Run(fmt.Sprint("offset=", offset), func(t *testing.T) { checkClosedHoldSibling(t, offset) })
	}
}

func checkClosedHoldSibling(t *testing.T, offset int) {
	t.Helper()
	f := heldFixture(t)
	claimCurrentHold(t, f)
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	sibling := fixtureHold(runID)
	sibling.Step, sibling.NodeID, sibling.PodName, sibling.PodUID = "test", "test-node", "test-pod", "test-uid"
	steps, err := f.store.native.Steps(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	steps[1].Status = stepmodel.StepRunning
	steps[1].Diagnostic = &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}
	steps[1].Attempts = []stepmodel.StepAttempt{{NodeID: sibling.NodeID, PodName: sibling.PodName, Status: stepmodel.StepRunning}}
	f.store.native.SeedSteps(runID, steps)
	f.holds.setLive(runID, []model.LiveHold{fixtureHold(runID), sibling})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: offset, Limit: 1})
	if err != nil || got.DisplayReason != "held for a fix" || got.AssistanceExclusion != (model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: "build"}) || len(got.Holds) != 1 || got.Holds[0].Step != sibling.Step || got.Steps[0].Status != []stepmodel.StepStatus{stepmodel.StepRunning, stepmodel.StepHeld}[offset] {
		t.Fatal("header did not follow live sibling", got, err)
	}
	checkServerAssistanceHeader(t, got, model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: sibling.Step})
	checkSiblingRunListHeaders(t, f, sibling.Step)
	if offset == 0 {
		checkReleasedSiblingStep(t, got.Steps[0])
	}
	stored, err := f.store.Run(t.Context(), runID)
	if err != nil || stored.Origin.AssistanceExclusion != (model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: "build"}) {
		t.Fatal("display changed frozen evidence", stored, err)
	}
}

func checkSiblingRunListHeaders(t *testing.T, f *fixture, step string) {
	t.Helper()
	for _, held := range []bool{false, true} {
		page, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: held})
		if err != nil || len(page.Runs) != 1 {
			t.Fatal("list lost held sibling", page, err)
		}
		checkServerAssistanceHeader(t, page.Runs[0], model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: step})
		if page.Runs[0].AssistanceExclusion != (model.AssistanceExclusion{}) {
			t.Fatal("list exposed detail-only frozen evidence", page.Runs[0].AssistanceExclusion)
		}
	}
}

func checkReleasedSiblingStep(t *testing.T, step stepmodel.RunStep) {
	t.Helper()
	if step.Status != stepmodel.StepRunning || step.Attempts[0].Status != stepmodel.StepRunning {
		t.Fatal("released step borrowed its sibling's hold", step)
	}
}

func TestCurrentHoldRowsFollowAttemptWithLiveSibling(t *testing.T) {
	f := heldFixture(t)
	old, live := fixtureHold(runID), fixtureHold(runID)
	live.Step, live.NodeID, live.PodName, live.PodUID = "test", "test-node", "test-pod", "test-uid"
	steps, err := f.store.native.Steps(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	steps[0].Attempts = append(steps[0].Attempts, stepmodel.StepAttempt{NodeID: "new-node", PodName: "new-pod", Status: stepmodel.StepRunning})
	steps[1].Status = stepmodel.StepRunning
	steps[1].Diagnostic = steps[0].Diagnostic
	steps[1].Attempts = []stepmodel.StepAttempt{{NodeID: live.NodeID, PodName: live.PodName, Status: stepmodel.StepRunning}}
	f.store.native.SeedSteps(runID, steps)
	f.holds.setLive(runID, []model.LiveHold{old, live})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Limit: 1})
	if err != nil || got.DisplayReason != "held for a fix" || len(got.Holds) != 1 || got.Holds[0].Step != live.Step || got.Steps[0].Status != stepmodel.StepRunning {
		t.Fatal("header rows retained a previous attempt", got, err)
	}
}
