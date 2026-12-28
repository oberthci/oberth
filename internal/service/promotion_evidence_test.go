package service_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromoteSkipsCancelledBuilds(t *testing.T) {
	t.Parallel()
	for _, count := range []int{1, 201, 400} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := setup(t)
			passed := promotionAdmission(f.seed(stepmodel.RunPassed))
			passed.Origin.AssistRequested = true
			f.store.native.SeedRun(passed)
			for i := range count {
				cancelled := passed.Clone()
				cancelled.ID, cancelled.Sequence = fmt.Sprintf("%032x", i+1000), 0
				cancelled.Ref = "refs/heads/accidental"
				cancelled.Status = stepmodel.RunCancelled
				cancelled.Origin.Assisted = true
				f.store.native.SeedRun(cancelled)
				f.store.native.SeedSteps(cancelled.ID, neutralPromotionSteps())
			}
			if count == 400 {
				_, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
				var refusal *publicerr.Error
				if !errors.As(err, &refusal) || refusal.Code() != publicerr.Unavailable || refusal.Reason() != "Build evidence scan limit reached." {
					t.Fatal("cancelled builds bypassed the scan bound", err)
				}
				return
			}
			out := promote(t, f)
			if out.TestedRunID != passed.ID || out.RunID != passed.ID || out.CommitSHA != head {
				t.Fatal("cancelled run shadowed passing evidence", out)
			}
			checkFastForwardRecord(t, f, out)
		})
	}
}

func TestPromoteNewestFailedBuildBlocksOlderPass(t *testing.T) {
	t.Parallel()
	for _, allowUntested := range []bool{false, true} {
		t.Run(fmt.Sprint(allowUntested), func(t *testing.T) {
			f := setup(t)
			passed := promotionAdmission(f.seed(stepmodel.RunPassed))
			f.store.native.SeedRun(passed)
			failed := passed.Clone()
			failed.ID, failed.Sequence, failed.Status = strings.Repeat("d", 32), 0, stepmodel.RunFailed
			f.store.native.SeedRun(failed)
			cancelled := failed.Clone()
			cancelled.ID, cancelled.Sequence, cancelled.Status = strings.Repeat("e", 32), 0, stepmodel.RunCancelled
			f.store.native.SeedRun(cancelled)
			f.store.native.SeedSteps(cancelled.ID, neutralPromotionSteps())
			f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
				base := strings.Repeat("b", 40)
				body := fmt.Sprintf("uplinks_may_promote: true\nallow_without_branch_ci: %t\n", allowUntested)
				return gitport.Ref{Name: "refs/heads/main", ObjectSHA: base, CommitSHA: base}, gitport.File{Bytes: []byte(body)}, nil
			}
			call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
			var refusal *publicerr.Error
			if call != nil || !errors.As(err, &refusal) || refusal.Code() != publicerr.Forbidden || refusal.Reason() != "Newest run failed." || publicerr.CheckMessage(refusal.Reason(), 40) != nil {
				t.Fatal("newest decisive failure did not block", err)
			}
			if !strings.Contains(refusal.Detail, "Run: "+failed.ID) || !strings.Contains(refusal.Detail, "Status: failed") || strings.Contains(refusal.Detail, cancelled.ID) || !strings.Contains(refusal.Detail, "Next:") {
				t.Fatal("refusal lost judged run, status or remedy", refusal)
			}
			if len(f.store.native.PublicationValues()) != 0 {
				t.Fatal("failed evidence published")
			}
		})
	}
}

func TestPromoteNonPassingRunDiagnostic(t *testing.T) {
	t.Parallel()
	for _, status := range []stepmodel.RunStatus{stepmodel.RunCancelled, stepmodel.RunQueued, stepmodel.RunRunning} {
		t.Run(string(status), func(t *testing.T) {
			f := setup(t)
			r := promotionAdmission(f.seed(stepmodel.RunPassed))
			if status != stepmodel.RunCancelled {
				r.ID, r.Sequence = strings.Repeat("d", 32), 0
			}
			r.Status = status
			f.store.native.SeedRun(r)
			call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
			var refusal *publicerr.Error
			want := "Newest run " + string(status) + "."
			if status == stepmodel.RunCancelled {
				want = "Cancelled build evidence incomplete."
			} else if !strings.Contains(fmt.Sprint(err), ".oberth/build.yaml") {
				t.Fatal("refusal lost the required workflow", err)
			}
			if call != nil || !errors.As(err, &refusal) || refusal.Code() != publicerr.Forbidden || refusal.Reason() != want || publicerr.CheckMessage(refusal.Reason(), 40) != nil {
				t.Fatal("non-passing evidence lost specific refusal", err)
			}
			if !strings.Contains(refusal.Detail, "Run: "+r.ID) || !strings.Contains(refusal.Detail, "Status: "+string(status)) {
				t.Fatal("refusal lost judged run or status", refusal)
			}
		})
	}
}

func TestPromotionRerunNeedsBuildWorkflow(t *testing.T) {
	for _, tc := range []struct {
		name, file                string
		assisted, excluded, rerun bool
	}{
		{"assisted optional", ".oberth/demo.yaml", true, false, false},
		{"excluded optional", ".oberth/demo.yaml", false, true, false},
		{"assisted build", ".oberth/build.yaml", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			r := promotionAdmission(f.seed(stepmodel.RunPassed))
			r.Origin.RequestedFile, r.Admission.SelectedFile = tc.file, tc.file
			r.Origin.Assisted, r.Origin.HoldExcluded = tc.assisted, tc.excluded
			f.store.native.SeedRun(r)
			call, err := f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
			var problem *publicerr.Error
			if call != nil || !errors.As(err, &problem) || problem.Code() != publicerr.Forbidden {
				t.Fatal("expected promotion refusal", err)
			}
			if strings.Contains(problem.Detail, "run_rerun") != tc.rerun || !tc.rerun && !strings.Contains(problem.Error(), ".oberth/build.yaml") {
				t.Fatal("promotion advice cannot produce a default build", problem, problem.Detail)
			}
		})
	}
}
