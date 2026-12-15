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
	if err != nil || len(out.Steps) != 1 || out.Steps[0].Status != stepmodel.StepHeld || out.Steps[0].Attempts[0].Status != stepmodel.StepHeld || out.Steps[0].DisplayReason != "held; not picked up yet, 20 min left" || out.AssistCount != 0 || out.Status != stepmodel.RunRunning {
		t.Fatal("hold before inspection is invisible", out, err)
	}
	stored, err := f.store.native.Steps(t.Context(), runID)
	if err != nil || stored[0].Status != stepmodel.StepRunning {
		t.Fatal("live view changed stored native status", stored, err)
	}
}

func TestRunGetHoldHeaderFollowsCurrentAttempt(t *testing.T) {
	for _, change := range []string{"released", "old node", "other pod"} {
		t.Run(change, func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			before, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil || before.DisplayReason != "held for a fix" || before.Steps[0].Status != stepmodel.StepHeld {
				t.Fatal("initial hold missing", before, err)
			}
			steps, err := f.store.native.Steps(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			if change == "released" {
				steps[0].Status, steps[0].Attempts[0].Status = stepmodel.StepFailed, stepmodel.StepFailed
			} else {
				changeViewHold(&h, &steps[0], change)
			}
			f.store.native.SeedSteps(runID, steps)
			f.holds.setLive(runID, []model.LiveHold{h})
			after, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
			if err != nil || after.DisplayReason == "held for a fix" || after.Steps[0].Status == stepmodel.StepHeld {
				t.Fatal("header retained a hold absent from the current attempt", after, err)
			}
		})
	}
}

func TestRunGetHoldHeaderOutsideStepPage(t *testing.T) {
	f := heldFixture(t)
	out, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID, Offset: 1, Limit: 1})
	if err != nil || out.DisplayReason != "held for a fix" || len(out.Steps) != 1 || out.Steps[0].Path != "test" || out.Steps[0].Status != stepmodel.StepPending {
		t.Fatal("paging hid a hold on another step", out, err)
	}
}

func TestHoldSummaryOnlyReadsKeepLiveObservation(t *testing.T) {
	f := heldFixture(t)
	requireRunListed(t, f, runRead{status: stepmodel.RunRunning, reason: "held for a fix"})
	status, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: "refs/heads/topic"})
	if err != nil || status.DisplayReason != "held for a fix" {
		t.Fatal("status lost its live hold", status, err)
	}
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Held: true})
	if err != nil || len(page.Runs) != 1 || page.Runs[0].DisplayReason != "held for a fix" {
		t.Fatal("held list lost its live hold", page, err)
	}
	repoDefaultTopic(f)
	call, err := f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{})
	repos, err := execute(t.Context(), call, err)
	if err != nil || len(repos.Repositories) != 1 || repos.Repositories[0].LatestRun == nil || repos.Repositories[0].LatestRun.DisplayReason != "held for a fix" {
		t.Fatal("repository summary lost its live hold", repos, err)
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

func TestUnknownHoldDetailUsesCanonicalVocabulary(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.AvailabilityUnknown, h.Actionable = true, false
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: h.Step, Name: "build", Status: stepmodel.StepRunning, Diagnostic: &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}, Attempts: []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}}})
	f.holds.setLive(runID, []model.LiveHold{h})
	view, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	if view.DisplayReason != "hold state unknown" || view.Detail != "Live holds for a fix could not be verified. List holds or retry." {
		t.Fatal("unknown hold uses a different name", view.DisplayReason, view.Detail)
	}
}
