package service_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestUnknownHoldStepNamesUseSelectorRemedy(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"exec", "resume", "abandon"} {
		t.Run(action, func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			audits := len(f.store.native.Audits())
			err = callWithUnknownHoldStep(t, f, action)
			p := publicerr.Classify(err)
			if err == nil || p.Code() != publicerr.InvalidInput || p.Reason() != "No hold matches the selected step." || p.Remedy() != "List the run's active holds and use a step name exactly as listed." {
				t.Fatal("unknown step lost selector guidance", err)
			}
			after, err := f.store.Run(t.Context(), runID)
			if err != nil || after.Revision != r.Revision || after.Assistance.Count != 0 || after.Origin.Assisted {
				t.Fatal("unknown step recorded assistance", after, err)
			}
			assertHoldRefusalWhen(t, f.store.native.Audits()[audits:], p.Reason(), action == "resume")
			f.holds.setLive(runID, []model.LiveHold{})
			checkGoneHoldRefusal(t, callWithUnknownHoldStep(t, f, action), "no active hold", model.HoldGoneRemedy)
		})
	}
}

func TestUnknownSiblingDoesNotMaskConfirmedHoldSelection(t *testing.T) {
	t.Parallel()
	f := heldFixture(t)
	healthy := fixtureHold(runID)
	unknown := healthy
	unknown.Step, unknown.NodeID, unknown.PodUID = "test", "sibling", "sibling-uid"
	unknown.AvailabilityUnknown, unknown.Actionable = true, false
	f.holds.setLive(runID, []model.LiveHold{unknown, healthy})
	selected := false
	f.holds.Execute = func(_ context.Context, _ stateport.Run, h model.LiveHold, _ apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
		selected = h.PodUID == healthy.PodUID
		return apicontract.ExecResult{}, nil
	}
	call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
	if _, err = execute(t.Context(), call, err); err != nil || !selected {
		t.Fatal("unknown sibling masked the sole confirmed hold", selected, err)
	}
}

func callWithUnknownHoldStep(t *testing.T, f *fixture, action string) error {
	t.Helper()
	switch action {
	case "exec":
		call, err := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Step: "wrong-template-name", Argv: []string{"true"}})
		_, err = execute(t.Context(), call, err)
		return err
	case "resume":
		h := fixtureHold(runID)
		call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: "wrong-template-name", PodUID: h.PodUID, HoldGeneration: h.Generation})
		_, err = execute(t.Context(), call, err)
		return err
	default:
		call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{Category: "outside-container", ID: runID, Step: "wrong-template-name"})
		_, err = execute(t.Context(), call, err)
		return err
	}
}

func TestImplicitHoldActionIgnoresReleasedSibling(t *testing.T) {
	for _, action := range []string{"exec", "resume", "abandon"} {
		t.Run(action, func(t *testing.T) {
			f := heldFixture(t)
			claimCurrentHold(t, f)
			call, err := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Step: "build", Category: "other", Reason: "source change"})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
			live := fixtureHold(runID)
			live.Step, live.NodeID, live.PodName, live.PodUID = "test", "sibling", "sibling-pod", "sibling-uid"
			f.holds.setLive(runID, []model.LiveHold{fixtureHold(runID), live})
			selected := false
			f.holds.Execute = func(_ context.Context, _ stateport.Run, h model.LiveHold, _ apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
				selected = h.PodUID == live.PodUID
				return apicontract.ExecResult{}, nil
			}
			f.holds.Stop = func(_ context.Context, _ stateport.Run, h model.LiveHold) error {
				selected = h.PodUID == live.PodUID
				return nil
			}
			f.holds.ResumeFunc = func(_ context.Context, _ stateport.Run, h model.LiveHold, _ service.HoldResumption) error {
				selected = h.PodUID == live.PodUID
				return nil
			}
			switch action {
			case "exec":
				call, e := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
				_, err = execute(t.Context(), call, e)
			case "resume":
				call, e := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, PodUID: live.PodUID, HoldGeneration: live.Generation})
				_, err = execute(t.Context(), call, e)
			default:
				call, e := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Category: "other", Reason: "source change"})
				_, err = execute(t.Context(), call, e)
			}
			if err != nil || !selected {
				t.Fatal("implicit action did not select live sibling", selected, err)
			}
		})
	}
}

// A single-container run has no step name; leaving the step out selects its hold.
func TestUnnamedHoldStepIsSelectedWithoutStep(t *testing.T) {
	for _, action := range []string{"exec", "abandon"} {
		t.Run(action, func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{HoldEligible: true, HoldArmed: true}}
			f.store.native.SeedRun(r)
			unnamed := fixtureHold(runID)
			unnamed.Step, unnamed.NodeID, unnamed.PodUID = "", "single-node", "single-uid"
			f.holds.setLive(runID, []model.LiveHold{unnamed})
			if err := f.s.Held(t.Context(), unnamed.HeldNotice); err != nil {
				t.Fatal(err)
			}
			selected := ""
			f.holds.Execute = func(_ context.Context, _ stateport.Run, h model.LiveHold, _ apicontract.RunHoldExecArgs) (apicontract.ExecResult, error) {
				selected = h.PodUID
				return apicontract.ExecResult{}, nil
			}
			f.holds.Stop = func(_ context.Context, _ stateport.Run, h model.LiveHold) error {
				selected = h.PodUID
				return nil
			}
			if action == "exec" {
				call, prepareErr := f.s.PrepareRunHoldExec(t.Context(), workerCaller(), apicontract.RunHoldExecArgs{ID: runID, Argv: []string{"true"}})
				_, err = execute(t.Context(), call, prepareErr)
			} else {
				call, prepareErr := f.s.PrepareRunHoldRelease(t.Context(), workerCaller(), apicontract.RunHoldReleaseArgs{ID: runID, Category: "infra", Reason: "installation maintenance"})
				_, err = execute(t.Context(), call, prepareErr)
			}
			if err != nil || selected != unnamed.PodUID {
				t.Fatal("unnamed hold was not selected", selected, err)
			}
		})
	}
}
