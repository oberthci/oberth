package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWithheldValidationPassKeepsReasonOnEveryRunView(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{admissioncontract.CredentialWithheldReason, admissioncontract.CredentialUnverifiedReason, ""} {
		t.Run(reason, func(t *testing.T) {
			f := setup(t)
			finishWithheldValidation(t, f, reason)
			checkWithheldRunViews(t, f, reason)
			f.restart(t)
			requireRunReads(t, f, runRead{status: stepmodel.RunPassed, reason: reason})
		})
	}
}

func TestPreviouslyFinishedWithheldPassIsQualified(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{admissioncontract.CredentialWithheldReason, admissioncontract.CredentialUnverifiedReason, ""} {
		for _, saved := range []string{"", "run passed"} {
			t.Run(reason+"/"+saved, func(t *testing.T) {
				f := setup(t)
				r := f.seed(stepmodel.RunPassed)
				r.DisplayReason = saved
				r.Admission.Plan.Entries[0].CredentialIntent = true
				r.Admission.Plan.Entries[0].CredentialReason = reason
				f.store.native.SeedRun(r)
				f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepPassed, DisplayReason: reason}, {Path: "test", Status: stepmodel.StepPassed}})
				for range 2 {
					checkWithheldRunViews(t, f, reason)
					f.restart(t)
				}
			})
		}
	}
}

func checkWithheldRunViews(t *testing.T, f *fixture, reason string) {
	t.Helper()
	requireRunReads(t, f, runRead{status: stepmodel.RunPassed, reason: reason})
	if got := waitRun(t, f, apicontract.WaitArgs{ID: runID}); got.Status != stepmodel.RunPassed || got.DisplayReason != reason {
		t.Fatal("wait lost withheld pass qualification", got)
	}
	repoDefaultTopic(f)
	page := listRepos(t, f, workerCaller(), true)
	if len(page.Repositories) != 1 || page.Repositories[0].LatestRun.DisplayReason != reason || len(page.Repositories[0].RecentRuns) != 1 || page.Repositories[0].RecentRuns[0].DisplayReason != reason {
		t.Fatal("repository summary or strip lost withheld pass qualification", page)
	}
	checkWithheldStepViews(t, f, reason)
}

func finishWithheldValidation(t *testing.T, f *fixture, reason string) {
	t.Helper()
	r := f.seed(stepmodel.RunRunning)
	r.Admission.Plan.Entries[0].CredentialIntent = true
	r.Admission.Plan.Entries[0].CredentialReason = reason
	f.store.native.SeedRun(r)
	steps := []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepPassed}, {Path: "test", Status: stepmodel.StepPassed}}
	if err := f.store.native.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: steps}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
}

func checkWithheldStepViews(t *testing.T, f *fixture, reason string) {
	t.Helper()
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
	if err != nil || len(got.Steps) != 2 || got.Steps[0].DisplayReason != reason || got.Steps[1].DisplayReason != "" {
		t.Fatal("step lost withholding or marked unrelated work", got.Steps, err)
	}
	if reason == admissioncontract.CredentialUnverifiedReason && (!strings.Contains(got.Detail, admissioncontract.CredentialUnverifiedRemedy) || !strings.Contains(got.Steps[0].Detail, admissioncontract.CredentialUnverifiedRemedy)) {
		t.Fatal("unverified run or step lost remedy", got)
	}
}
