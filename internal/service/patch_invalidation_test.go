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
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, View: "full", StepLimit: 1})
	out, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Steps) != 1 || out.Steps[0].DisplayReason != "" || !strings.Contains(out.Steps[0].Detail, "Passed before patch.") {
		t.Fatal("step lost stale qualification", out.Steps)
	}
	assertPatchPrediction(t, out.RunSummary)
	get, err = f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, View: "full", StepOffset: 1, StepLimit: 1})
	out, err = execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Steps) != 1 || strings.Contains(out.Steps[0].Detail, "Passed before patch.") {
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
	if r.Status != stepmodel.RunPassed || r.DisplayReason != "passed before patch; not predictive" || !strings.Contains(r.Detail, "Steps passed before patch: 1.") || strings.Contains(r.Detail, "contracts") || !strings.Contains(r.Detail, "unassisted") {
		t.Fatal("native pass presented as predictive", r)
	}
}

func TestPatchHistorySummaryCallers(t *testing.T) {
	f := finishedPatchRun(t)
	status, err := f.s.PrepareStatus(t.Context(), workerCaller(), apicontract.StatusArgs{Repo: repository, Ref: "refs/heads/topic"})
	summary, err := execute(t.Context(), status, err)
	if err != nil {
		t.Fatal(err)
	}
	assertPatchPrediction(t, summary)
	if len(summary.PassedBeforePatch) != 0 {
		t.Fatal("status carries patch name list")
	}
	repoDefaultTopic(f)
	list, err := f.s.PrepareRepoList(t.Context(), workerCaller(), apicontract.RepoListArgs{Repo: repository, RecentRuns: true})
	page, err := execute(t.Context(), list, err)
	if err != nil || len(page.Repositories) != 1 || page.Repositories[0].LatestRun == nil {
		t.Fatal(page, err)
	}
	assertPatchPrediction(t, *page.Repositories[0].LatestRun)
	if len(page.Repositories[0].LatestRun.PassedBeforePatch) != 0 {
		t.Fatal("repository summary carries patch name list")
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
	if err != nil || out.Status != stepmodel.RunFailed || out.DisplayReason != "exited with code 7" || len(out.Steps) != 2 || out.Steps[1].DisplayReason != "exited with code 7" || out.Steps[0].DisplayReason != "" || !strings.Contains(out.Steps[0].Detail, "Passed before patch.") {
		t.Fatal("stale pass masked native failure", out, err)
	}
}

func TestPatchStepHistoryPreservesFinalOutcome(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepRunning, stepmodel.StepSkipped} {
		t.Run(string(status), func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Status, r.Origin.Assisted, r.Origin.PassedBeforePatch = stepmodel.RunFailed, true, []string{"contracts"}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", ParallelGroup: 1, Status: status, DisplayReason: "exited with code 0", Detail: "Native step detail."}, {Path: "build", ParallelGroup: 1, Status: stepmodel.StepPassed}})
			get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
			out, err := execute(t.Context(), get, err)
			if err != nil || len(out.Steps) != 2 {
				t.Fatal(out, err)
			}
			step := out.Steps[0]
			if step.Status != status || step.DisplayReason != "exited with code 0" || strings.Contains(step.Detail, "native detail restricted") || strings.Contains(step.Detail, "Passed before patch.") != (status == stepmodel.StepPassed) || out.Steps[1].Detail != "" {
				t.Fatal("history replaced final outcome or native detail", out.Steps)
			}
		})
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

func TestInFlightPatchPassesOnEveryRunSurface(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepRunning, stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepSkipped} {
		t.Run(string(status), func(t *testing.T) {
			checkInFlightPatchPass(t, status)

		})
	}
}

func TestFinishedPatchReasonRequiresPassedStep(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepSkipped, stepmodel.StepFailed, stepmodel.StepRunning} {
		t.Run(string(status), func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Status, r.Origin.Assisted = stepmodel.RunRunning, true
			r.Origin.PrePatchInFlight = []string{"contracts"}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", Status: status}, {Path: "build", Status: stepmodel.StepPassed}})
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: runID, Status: stepmodel.RunPassed}); err != nil {
				t.Fatal(err)
			}
			stored, err := f.store.Run(t.Context(), runID)
			want := status == stepmodel.StepPassed
			if err != nil || (stored.DisplayReason == "passed before patch; not predictive") != want {
				t.Fatal("terminal reason disagrees with qualified steps", stored.DisplayReason, err)
			}
			assertInFlightPatchPages(t, f, want)
			wait, err := f.s.PrepareRunWait(t.Context(), workerCaller(), apicontract.RunWaitArgs{ID: runID})
			out, err := execute(t.Context(), wait, err)
			if err != nil || out.Run == nil || (out.Run.DisplayReason == "passed before patch; not predictive") != want {
				t.Fatal("wait reason disagrees with qualified steps", out, err)
			}
		})
	}
}

func assertInFlightPatchPages(t *testing.T, f *fixture, want bool) {
	t.Helper()
	next, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, View: "full", StepOffset: 1, StepLimit: 1})
	page, err := execute(t.Context(), next, err)
	if err != nil || len(page.Steps) != 1 || strings.Contains(page.Steps[0].Detail, "Passed before patch.") || (len(page.PassedBeforePatch) == 1) != want {
		t.Fatal("paging lost invalidation or marked a later checkout", page, err)
	}
	list, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), apicontract.RunListArgs{})
	rows, err := execute(t.Context(), list, err)
	if err != nil || len(rows.Runs) != 1 || len(rows.Runs[0].PassedBeforePatch) != 0 || strings.Contains(rows.Runs[0].Detail, "Steps passed before patch: 1.") != want {
		t.Fatal("run list lost in-flight qualification", rows, err)
	}
}

func checkInFlightPatchPass(t *testing.T, status stepmodel.StepStatus) {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	// Reopen persisted origin facts into a fresh value, independently of native progress.
	body := []byte(`{"pre_patch_in_flight":["contracts"]}`)
	if err := json.Unmarshal(body, &r.Origin); err != nil {
		t.Fatal(err)
	}
	r.Status, r.Origin.Assisted = stepmodel.RunRunning, true
	if status == stepmodel.StepFailed {
		r.Status, r.DisplayReason = stepmodel.RunFailed, "exited with code 7"
	}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "contracts", Status: status, DisplayReason: "exited with code 0"}, {Path: "build", Status: stepmodel.StepPassed}})
	get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, View: "full", StepLimit: 1})
	out, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}
	want := status == stepmodel.StepPassed
	if len(out.Steps) != 1 || out.Steps[0].DisplayReason != "exited with code 0" || strings.Contains(out.Steps[0].Detail, "Passed before patch.") != want || (len(out.PassedBeforePatch) == 1) != want {
		t.Fatal("in-flight step qualified before passing, or its pass was missed", out)
	}
	if status == stepmodel.StepFailed && (out.Status != stepmodel.RunFailed || out.DisplayReason != "exited with code 7") {
		t.Fatal("native failure was masked", out)
	}
	assertInFlightPatchPages(t, f, want)

}
