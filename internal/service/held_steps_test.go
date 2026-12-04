package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunGetShowsVerifiedHeldStepBeforeAnyExec(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State = "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: h.Step, Name: "vet", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}})
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	out, err := execute(t.Context(), call, err)
	if err != nil || len(out.Steps) != 1 || out.Steps[0].Status != stepmodel.StepHeld || out.Steps[0].Attempts[0].Status != stepmodel.StepHeld || out.Steps[0].DisplayReason != "held for debugging" || out.AssistCount != 0 || out.Status != stepmodel.RunRunning {
		t.Fatal("hold before inspection is invisible", out, err)
	}
	stored, err := f.store.native.Steps(t.Context(), runID)
	if err != nil || stored[0].Status != stepmodel.StepRunning {
		t.Fatal("live view changed stored native status", stored, err)
	}
}

func TestRunGetDoesNotProjectUnverifiedOrOldHolds(t *testing.T) {
	for _, change := range []string{"unknown", "rerunning", "old node", "other pod", "other step", "other run", "no generation", "no UID", "terminal"} {
		t.Run(change, func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			h.State = "held"
			step := stepmodel.RunStep{Path: h.Step, Name: "vet", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}
			changeViewHold(&h, &step, change)
			if change == "terminal" {
				r, err := f.store.native.Run(t.Context(), runID)
				if err != nil {
					t.Fatal(err)
				}
				r.Status = stepmodel.RunFailed
				f.store.native.SeedRun(r)
			}
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{step})
			f.holds.setLive(runID, []model.LiveHold{h})
			out, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			want := stepmodel.StepRunning
			if change == "unknown" {
				want = stepmodel.StepUnknown
			}
			if err != nil || len(out.Steps) != 1 || out.Steps[0].Status != want {
				t.Fatal("unverified or previous hold changed the step", out, err)
			}
		})
	}
}

func changeViewHold(h *model.LiveHold, step *stepmodel.RunStep, change string) {
	switch change {
	case "unknown":
		h.AvailabilityUnknown = true
	case "rerunning":
		h.State = "rerunning"
	case "old node":
		step.Attempts = append(step.Attempts, stepmodel.StepAttempt{NodeID: "current", PodName: h.PodName, Status: stepmodel.StepRunning})
	case "other pod":
		h.PodName = "replacement"
	case "other step":
		h.Step = "another"
	case "other run":
		h.RunID = "another"
	case "no generation":
		h.Generation = 0
	case "no UID":
		h.PodUID = ""
	}
}

func TestUnknownHoldOnlyChangesItsCurrentStep(t *testing.T) {
	for _, change := range []string{"unknown", "old node", "other pod", "other step", "other run"} {
		t.Run(change, func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			h.AvailabilityUnknown, h.Actionable = true, false
			step := stepmodel.RunStep{Path: h.Step, Name: "build", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}
			changeViewHold(&h, &step, change)
			sibling := stepmodel.RunStep{Path: "test", Name: "test", Status: stepmodel.StepRunning, Diagnostic: step.Diagnostic, Attempts: []stepmodel.StepAttempt{{NodeID: "test-node", PodName: "test-pod", Status: stepmodel.StepRunning}}}
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{step, sibling})
			f.holds.setLive(runID, []model.LiveHold{h})
			out, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil || len(out.Steps) != 2 {
				t.Fatal(out, err)
			}
			want := stepmodel.StepRunning
			if change == "unknown" {
				want = stepmodel.StepUnknown
			}
			if out.Steps[0].Status != want || out.Steps[0].Attempts[len(step.Attempts)-1].Status != want || out.Steps[1].Status != stepmodel.StepRunning || out.Steps[1].Attempts[0].Status != stepmodel.StepRunning {
				t.Fatal("one unknown hold changed another running attempt", out.Steps)
			}
		})
	}
}
