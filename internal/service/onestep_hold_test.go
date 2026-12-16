package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func oneStepServiceFixture(t *testing.T) (*fixture, model.LiveHold) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries[0].Path, r.Admission.Plan.Entries[0].Name = "", "entry"
	f.store.native.SeedRun(r)
	h := fixtureHold(runID)
	h.Step = ""
	f.holds.setLive(runID, []model.LiveHold{h})
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "", Name: "entry", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: r.Origin.NativeUID()}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}})
	return f, h
}

func TestNamedRootReleaseDoesNotReadSiblingCompletion(t *testing.T) {
	f, root := oneStepServiceFixture(t)
	sibling := root
	sibling.Step, sibling.NodeID, sibling.PodUID = "test", "sibling", "sibling-uid"
	f.holds.setLive(runID, []model.LiveHold{sibling})
	call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "test", Category: "infra"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	f.holds.setLive(runID, nil)
	exec, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "entry", Argv: []string{"true"}})
	_, err = execute(t.Context(), exec, err)
	if publicerr.Classify(err).Reason() == model.HoldReleasedReason {
		t.Fatal("named root selected another step's release", err)
	}
	if err == nil {
		t.Fatal("missing root accepted an inspection")
	}
	f.holds.setLive(runID, []model.LiveHold{root})
	release, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "entry", Category: "infra"})
	if _, err = execute(t.Context(), release, err); err != nil {
		t.Fatal("named root did not use its empty plan path", err)
	}
	f.holds.setLive(runID, nil)
	exec, err = f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "entry", Argv: []string{"true"}})
	_, err = execute(t.Context(), exec, err)
	if publicerr.Classify(err).Reason() != model.HoldReleasedReason {
		t.Fatal("old empty-path release was lost for the named root", err)
	}
}
