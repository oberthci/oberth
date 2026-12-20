package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNewGenerationExclusionOutsideStepPage(t *testing.T) {
	f := heldFixture(t)
	claimCurrentHold(t, f)
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	h := fixtureHold(runID)
	h.Generation++
	f.holds.setLive(runID, []model.LiveHold{h})
	full, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || full.Steps[0].Status != stepmodel.StepHeld || full.AssistanceExclusion.Reason != model.AssistanceHeld {
		t.Fatal("setup", full, err)
	}
	page, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("generation=%d full header=%q paged header=%q paged reason=%q", h.Generation, full.AssistanceExclusion.Reason, page.AssistanceExclusion.Reason, page.DisplayReason)
	if page.AssistanceExclusion != full.AssistanceExclusion {
		t.Fatal("frozen hold exclusion changed with step pagination")
	}
}

func TestReleasedStepWithLiveSiblingRefusal(t *testing.T) {
	for _, action := range []string{"exec", "resume", "abandon"} {
		t.Run(action, func(t *testing.T) { checkReleasedSiblingRefusal(t, action) })
	}
}

func checkReleasedSiblingRefusal(t *testing.T, action string) {
	t.Helper()
	f := heldFixture(t)
	claimCurrentHold(t, f)
	q := apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"}
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	sibling := fixtureHold(runID)
	sibling.Step, sibling.NodeID, sibling.PodName, sibling.PodUID = "test", "test-node", "test-pod", "test-uid"
	f.holds.setLive(runID, []model.LiveHold{sibling})
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error {
		t.Fatal("released selector dispatched abandon")
		return nil
	}
	f.holds.Execute = func(context.Context, stateport.Run, model.LiveHold, apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		t.Fatal("released selector dispatched exec")
		return apicontract.ExecResult{}, nil
	}
	f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
		t.Fatal("released selector dispatched resume")
		return nil
	}
	writes := f.store.Calls()["Assist"]
	p := publicerr.Classify(repeatReleasedAction(t, f, action))
	if p.Code() != publicerr.Conflict || p.Reason() != model.HoldReleasedReason || p.Remedy() != "List holds again before choosing another action." || f.store.Calls()["Assist"] != writes {
		t.Fatal("second action lost recorded closed-cycle cause or wrote assistance", p)
	}
}

func repeatReleasedAction(t *testing.T, f *fixture, action string) error {
	t.Helper()
	switch action {
	case "exec":
		call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "build", Argv: []string{"true"}})
		_, err = execute(t.Context(), call, err)
		return err
	case "resume":
		call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: "pod-uid", HoldGeneration: 1})
		_, err = execute(t.Context(), call, err)
		return err
	default:
		call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
		_, err = execute(t.Context(), call, err)
		return err
	}
}

func TestUnrequestedHeldNoticeDiagnostic(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.AssistRequested = false
	f.store.native.SeedRun(r)
	before, readErr := f.store.Events(t.Context(), stateport.EventFilter{Kinds: []model.EventKind{model.EventRunHeld}, Limit: 10})
	if readErr != nil {
		t.Fatal(readErr)
	}
	err = f.s.Held(t.Context(), fixtureHold(runID).HeldNotice)
	p := publicerr.Classify(err)
	events, readErr := f.store.Events(t.Context(), stateport.EventFilter{Kinds: []model.EventKind{model.EventRunHeld}, Limit: 10})
	if readErr != nil {
		t.Fatal(readErr)
	}
	t.Logf("unrequested notice: code=%q reason=%q remedy=%q events=%d", p.Code(), p.Reason(), p.Remedy(), len(events.Events))
	if err == nil || p.Code() != publicerr.InvalidTransition || p.Reason() != "assistance not requested" || p.Remedy() != "Start a new run with -o oberth.assist=1 before using hold actions." || len(events.Events) != len(before.Events) {
		t.Fatal("unrequested notice lost refusal contract")
	}
}
