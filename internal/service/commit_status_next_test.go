package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCommitStatusNextAdviceByRefAndSHA(t *testing.T) {
	for _, advice := range []string{"promote", "rerun", "early failure"} {
		t.Run(advice, func(t *testing.T) {
			checkCommitStatusNextAdvice(t, advice)
		})
	}
}

func checkCommitStatusNextAdvice(t *testing.T, advice string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	want := "oberth promote " + head
	switch advice {
	case "rerun":
		r.Status = stepmodel.RunFailed
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
		want = "oberth run rerun " + runID
	case "early failure":
		r.Status = stepmodel.RunFailed
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		r.Passed, r.Failed = 1, 1
		want = "git push oberth HEAD -o oberth.run=1"
	}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}, {Path: "test", Name: "test", Status: stepmodel.StepFailed}})
	before := f.store.Calls()
	var status apicontract.Definition
	for _, d := range apicontract.Definitions(f.s.Bindings()) {
		if d.Name == "commit_status" {
			status = d
		}
	}
	if !status.Bound {
		t.Fatal("commit_status handler is missing")
	}
	for _, ref := range []string{r.Ref, head} {
		t.Run(ref, func(t *testing.T) {
			call, err := status.Prepare(t.Context(), workerCaller(), &apicontract.StatusArgs{Repo: repository, Ref: ref})
			out, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			got := out.(stepmodel.RunSummary)
			if got.ID != r.ID || got.Status != r.Status {
				t.Fatalf("commit_status returned a different run: %+v", got)
			}
			requireNextAdvice(t, got, want)
			t.Logf("next=%q", nextTestText(got.Next))
		})
	}
	requireAdviceReadOnly(t, f, before)
}
