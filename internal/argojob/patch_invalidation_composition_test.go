package argojob_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/service"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldLinearPatchResumeGreen(t *testing.T) {
	f, _ := patchNative(t)
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[0].SourceScope = "main"
	owner.SeedRun(r)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "capture" {
			q.Command = slices.Clone(q.Command)
			q.Command[1] = "preview"
		}
		return transport(ctx, q)
	}
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	if f.writes != 1 || f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("linear fix did not dispatch exactly one in-Pod rerun", f.writes, f.dispatches, f.pods.Deletes)
	}
	r, err = owner.Run(t.Context(), r.ID)
	compositionOK(t, err)
	if r.Assistance.Patch.Size == 0 || len(r.Origin.PassedBeforePatch) != 0 || len(r.Origin.PrePatchInFlight) != 0 {
		t.Fatal("held step invalidated its own patched rerun", r.Assistance, r.Origin)
	}
	owner.SeedSteps(r.ID, []stepmodel.RunStep{{Path: f.request.Hold.Step, Status: stepmodel.StepPassed}})
	svc := conditionalService(t, compositionStore(t), owner)
	compositionOK(t, svc.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: stepmodel.RunPassed}))
	r, err = owner.Run(t.Context(), r.ID)
	compositionOK(t, err)
	if r.Status != stepmodel.RunPassed || strings.Contains(r.DisplayReason, "passed before patch") {
		t.Fatal("linear patched green was qualified as stale", r.RunSummary)
	}
}
