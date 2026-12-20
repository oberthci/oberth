package argojob_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCompletedStepDoesNotPromiseInitialHoldPatch(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepSkipped} {
		t.Run(string(status), func(t *testing.T) {
			f, _ := patchNative(t)
			f.config.Cache.(*fake.Cache).PodObjects = nil
			f.config.Runs.(*statefake.Runs).SeedSteps(f.request.Binding.RunID, []stepmodel.RunStep{{Path: f.request.Hold.Step, Status: status}})
			page, err := newTestExecutor(t, f.config).RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{Step: f.request.Hold.Step})
			p := publicerr.Classify(err)
			if err == nil || p.Reason() != "Selected step is not held." || p.Remedy() != "No step is held now; read the patch after the run ends: oberth run patch <run>." {
				t.Fatalf("completed %s step promised a future hold: %v", status, err)
			}
			if page.Patch != "" || f.writes != 0 || f.dispatches != 0 {
				t.Fatal("non-held step changed execution", page, f.writes, f.dispatches)
			}
		})
	}
}

func TestSourceFreePatchAfterLastHold(t *testing.T) {
	f := liveResume(t)
	b := f.request.Binding
	f.config.Cache.(*fake.Cache).PodObjects = nil
	f.config.Runs.(*statefake.Runs).SeedSteps(b.RunID, []stepmodel.RunStep{{Path: f.request.Hold.Step, Status: stepmodel.StepPassed}})
	e := newTestExecutor(t, f.config)
	for _, step := range []string{"", f.request.Hold.Step} {
		page, err := e.RunPatch(t.Context(), b, assistpatch.ReadRequest{Step: step})
		p := publicerr.Classify(err)
		if err == nil || page.Metadata.Digest != "" || p.ID != "assist_patch" || len(p.Context) != 1 || p.Context[0] != "next: oberth run wait "+b.RunID+" --until held" {
			t.Fatalf("step %q needs a wait, no terminal patch is available: %v", step, err)
		}
	}
}
