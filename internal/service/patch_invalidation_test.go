package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPassedBeforePatchAppearsOnEveryRunSurface(t *testing.T) {
	f := finishedPatchRun(t)
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, StepLimit: 1})
	out, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Steps) != 1 || out.Steps[0].DisplayReason != "passed before patch" {
		t.Fatal("step lost stale qualification", out.Steps)
	}
	assertPatchPrediction(t, out.RunSummary)
	get, err = f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, StepOffset: 1, StepLimit: 1})
	out, err = execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Steps) != 1 || out.Steps[0].DisplayReason == "passed before patch" {
		t.Fatal("later step incorrectly stale", out.Steps)
	}
	assertPatchPrediction(t, out.RunSummary)
	list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Runs) != 1 {
		t.Fatal(page, err)
	}
	assertPatchPrediction(t, page.Runs[0].RunSummary)
	wait, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID})
	finished, err := execute(t.Context(), wait, err)
	if err != nil || finished.Run == nil {
		t.Fatal(finished, err)
	}
	assertPatchPrediction(t, *finished.Run)
}

func finishedPatchRun(t *testing.T) *fixture {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.Origin.Assisted = stepmodel.RunRunning, true
	if err = json.Unmarshal([]byte(`{"passed_before_patch":["contracts"]}`), &r.Origin); err != nil {
		t.Fatal(err)
	}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", Status: stepmodel.StepPassed}, {Path: "build", Status: stepmodel.StepPassed}})
	if err = f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	stored, err := f.store.Run(t.Context(), runID)
	if err != nil || stored.DisplayReason != "passed before patch; not predictive" {
		t.Fatal("terminal record lost qualification", stored, err)
	}
	return f
}

func assertPatchPrediction(t *testing.T, r stepmodel.RunSummary) {
	t.Helper()
	if r.Status != stepmodel.RunPassed || r.DisplayReason != "passed before patch; not predictive" || !strings.Contains(r.Detail, "contracts") || !strings.Contains(r.Detail, "unassisted") || len(r.PassedBeforePatch) != 1 || r.PassedBeforePatch[0] != "contracts" {
		t.Fatal("native pass presented as predictive", r)
	}
}

func TestPassedBeforePatchDoesNotMaskNativeFailure(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.DisplayReason = stepmodel.RunFailed, "exited with code 7"
	r.Origin.Assisted, r.Origin.PassedBeforePatch = true, []string{"contracts"}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", Status: stepmodel.StepPassed}, {Path: "build", Status: stepmodel.StepFailed, DisplayReason: "exited with code 7"}})
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	out, err := execute(t.Context(), get, err)
	if err != nil || out.Status != stepmodel.RunFailed || out.DisplayReason != "exited with code 7" || len(out.Steps) != 2 || out.Steps[1].DisplayReason != "exited with code 7" || out.Steps[0].DisplayReason != "passed before patch" {
		t.Fatal("stale pass masked native failure", out, err)
	}
}

func TestPassedBeforePatchRetainsHoldReportWarning(t *testing.T) {
	f := finishedPatchRun(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Diagnostic = &stepmodel.NativeDiagnostic{HoldReportUnavailable: true}
	f.store.native.SeedRun(r)
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	out, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	assertPatchPrediction(t, out.RunSummary)
	if !strings.Contains(out.Detail, "Hold result reporting unavailable; assistance outcomes may be incomplete.") {
		t.Fatal("stale pass qualification hid hold-report warning", out.Detail)
	}
}
