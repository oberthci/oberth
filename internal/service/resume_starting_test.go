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

func startingHoldFixture(t *testing.T, step string) *fixture {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunQueued
	r.Admission.Plan.Entries[0].Path = step
	r.Admission.Plan.Entries[0].HoldArmed = true
	r.Admission.Plan.Entries[0].HoldEligible = true
	f.store.native.SeedRun(r)
	h := fixtureHold(runID)
	h.Step, h.State = step, "held"
	f.holds.setLive(runID, []model.LiveHold{h})
	return f
}

func TestOfferedHoldResumesBeforeRunProjection(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"build", ""} {
		t.Run("step="+step, func(t *testing.T) {
			f := startingHoldFixture(t, step)
			list, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
			if err != nil {
				t.Fatal(err)
			}
			page, err := list(t.Context())
			if err != nil || len(page.Holds) != 1 || page.Holds[0].State != "held" {
				t.Fatal("queued run did not offer its live hold", page, err)
			}
			h := page.Holds[0]
			execStartingHold(t, f, h)
			checkStartingHoldResume(t, f, h)
		})
	}
}

func checkStartingSelection(t *testing.T, r stateport.Run, want, got model.LiveHold) {
	t.Helper()
	if r.Status != stepmodel.RunQueued || got.PodUID != want.PodUID || got.Generation != want.Generation || got.NodeID != want.NodeID || got.Step != want.Step {
		t.Fatal("action changed the offered hold", r.Status, got)
	}
}

func execStartingHold(t *testing.T, f *fixture, h model.LiveHold) {
	t.Helper()
	execs := 0
	f.holds.Execute = func(_ context.Context, r stateport.Run, selected model.LiveHold, _ apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		execs++
		checkStartingSelection(t, r, h, selected)
		return apicontract.ExecResult{Stdout: "fixed"}, nil
	}
	inspect, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: h.Step, Argv: []string{"repair"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = inspect(t.Context()); err != nil || execs != 1 {
		t.Fatal("offered hold could not execute", execs, err)
	}
}

func checkStartingHoldResume(t *testing.T, f *fixture, h model.LiveHold) {
	t.Helper()
	resumes := 0
	f.holds.ResumeFunc = func(ctx context.Context, r stateport.Run, selected model.LiveHold, q service.HoldResumption) error {
		checkStartingSelection(t, r, h, selected)
		operation, err := acceptHeldDispatch(ctx, q)
		if err == nil {
			f.checkCycleBeforeDispatch(ctx, t, selected, operation)
			resumes++
		}
		return err
	}
	out, err := resumeLive(t, f, h)
	if err != nil || resumes != 1 || out != (apicontract.ResumeResult{Run: runID, Mode: "held", Cycle: 1}) {
		t.Fatal("offered hold could not resume while queued", out, resumes, err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil || r.Status != stepmodel.RunQueued || !r.Origin.Assisted || r.Assistance.Count != 1 {
		t.Fatal("resume changed projection or lost the exec cycle", r, err)
	}
}

func TestLiveResumeRefusalsUseCurrentHoldRemedy(t *testing.T) {
	t.Parallel()
	for _, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning} {
		for _, reason := range []string{"hold generation changed", "commit excludes patch and from_step", "run cannot resume", "default branch cannot resume"} {
			t.Run(string(status)+"/"+reason, func(t *testing.T) {
				f := startingHoldFixture(t, "build")
				r, _ := f.store.Run(t.Context(), runID)
				r.Status = status
				f.store.native.SeedRun(r)
				f.holds.ResumeFunc = func(context.Context, stateport.Run, model.LiveHold, service.HoldResumption) error {
					t.Fatal("invalid live resume reached native dispatch")
					return nil
				}
				q := apicontract.RunResumeArgs{ID: runID, Step: "build", PodUID: fixtureHold(runID).PodUID, HoldGeneration: 1}
				switch reason {
				case "hold generation changed":
					h := fixtureHold(runID)
					h.Generation, h.State = 2, "held"
					f.holds.setLive(runID, []model.LiveHold{h})
				case "run cannot resume":
					r.CommitSHA = nil
					f.store.native.SeedRun(r)
				case "default branch cannot resume":
					r.Ref = "refs/heads/main"
					f.store.native.SeedRun(r)
				default:
					q.Commit, q.FromStep = head, "gen"
				}
				call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), q)
				if err == nil {
					_, err = call(t.Context())
				}
				checkLiveHoldRemedy(t, err, reason)
				after, err := f.store.Run(t.Context(), runID)
				if err != nil || after.Revision != r.Revision || after.Assistance.Count != 0 || after.Origin.Assisted {
					t.Fatal("refused resume recorded assistance", after, err)
				}
			})
		}
	}
}

func checkLiveHoldRemedy(t *testing.T, err error, reason string) {
	t.Helper()
	p := publicerr.Classify(err)
	remedy := model.HoldRetryRemedy
	switch reason {
	case "run cannot resume", "default branch cannot resume":
		remedy = model.HoldAbandonRemedy
	case "commit excludes patch and from_step":
		remedy = "Push the fix without starting a run, then resume the current hold with the full commit."
	}
	if err == nil || p.Reason() != reason || len(p.Reason()) > 40 || len(p.Remedy()) > 120 || p.Remedy() != remedy {
		t.Fatal("live refusal lost actionable remedy", err)
	}
}

func TestHeldExecAndResumedPassRefusesPromotion(t *testing.T) {
	f := startingHoldFixture(t, "build")
	h := fixtureHold(runID)
	execStartingHold(t, f, h)
	checkStartingHoldResume(t, f, h)
	checkInspectedPassedRun(t, f)
}
