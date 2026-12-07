package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromotionReuseKeyIsCommitRatherThanTree(t *testing.T) {
	t.Parallel()
	for _, sameTree := range []bool{false, true} {
		t.Run(map[bool]string{false: "changed-tree", true: "same-tree-new-commit"}[sameTree], func(t *testing.T) {
			f := setup(t)
			f.seed(stepmodel.RunPassed)
			result := strings.Repeat("d", 40)
			tree := strings.Repeat("e", 40)
			if sameTree {
				tree = strings.Repeat("c", 40)
			}
			f.moving.Prepare = func(_ context.Context, q gitport.PromotionRequest) (gitport.Promotion, error) {
				return gitport.Promotion{Result: gitport.Ref{Name: q.Target.Name, ObjectSHA: result, CommitSHA: result}, Tree: tree}, nil
			}
			out := promote(t, f)
			if out.RunID == runID || out.CommitSHA != result || len(f.store.native.PublicationValues()) != 0 {
				t.Fatal("new commit reused earlier pass", out)
			}
		})
	}
}

func TestRunCheckReinspectsChangedCommitAndPipeline(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.seed(stepmodel.RunPassed)
	reads := 0
	f.exec.InspectFunc = func(_ context.Context, q service.CheckRequest) (apicontract.RunCheckResult, error) {
		reads++
		return apicontract.RunCheckResult{OK: reads == 1, Repo: q.Request.Repo, Ref: q.Request.Ref}, nil
	}
	for i := range 3 {
		args := apicontract.RunCheckArgs{Repo: repository, Ref: head}
		if i == 1 {
			args.Ref = strings.Repeat("d", 40)
		}
		if i == 2 {
			args.Files = []apicontract.RunCheckArgsFilesItem{{Path: ".oberth/build.yaml", Content: "new pipeline"}}
		}
		call, err := f.s.PrepareRunCheck(t.Context(), workerCaller(), args)
		if err != nil {
			t.Fatal(err)
		}
		result, err := call(t.Context())
		if err != nil || result.OK != (i == 0) || reads != i+1 {
			t.Fatal("check reused a passed result", result, reads, err)
		}
	}
}

func TestCancelledBuildReuseDoesNotCrossCommits(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"neutral", "older-commit", "unrelated-cancellation", "pipeline", "failed-attempt"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			old := promotionAdmission(f.seed(stepmodel.RunPassed))
			cancelled := old.Clone()
			cancelled.ID, cancelled.Sequence, cancelled.Status = strings.Repeat("e", 32), 0, stepmodel.RunCancelled
			cancelled.Admission.RunID = cancelled.ID
			steps := changePromotionReuse(&old, &cancelled, change)
			f.store.native.SeedRun(old)
			f.store.native.SeedRun(cancelled)
			f.store.native.SeedSteps(cancelled.ID, steps)
			if change == "neutral" || change == "unrelated-cancellation" {
				out := promote(t, f)
				if out.TestedRunID != old.ID || out.CommitSHA != head {
					t.Fatal("eligible branch history lost its compatible pass", out)
				}
				checkFastForwardRecord(t, f, out)
				return
			}
			call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
			if err == nil || call != nil || len(f.store.native.PublicationValues()) != 0 {
				t.Fatal("cancelled build crossed its commit, pipeline or neutrality boundary", err)
			}
		})
	}
}

func changePromotionReuse(old, cancelled *stateport.Run, change string) []stepmodel.RunStep {
	steps := neutralPromotionSteps()
	switch change {
	case "older-commit":
		old.CommitSHA, old.ObjectSHA = new(strings.Repeat("d", 40)), strings.Repeat("d", 40)
		old.Admission.CommitSHA, old.Admission.ObjectSHA = *old.CommitSHA, old.ObjectSHA
	case "unrelated-cancellation":
		cancelled.CommitSHA, cancelled.ObjectSHA = new(strings.Repeat("d", 40)), strings.Repeat("d", 40)
		cancelled.Admission.CommitSHA, cancelled.Admission.ObjectSHA = *cancelled.CommitSHA, cancelled.ObjectSHA
		steps[0].Status = stepmodel.StepFailed
	case "pipeline":
		changePromotionInputs(cancelled, "file-blob")
	case "failed-attempt":
		*cancelled, steps = cancelledBuildEvidence(*cancelled, "failed-attempt")
	}
	return steps
}
