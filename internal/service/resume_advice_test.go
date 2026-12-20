package service_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const plainRerunAdvice = "No hold recorded. Rerun for a full unassisted run."
const readLogsAdvice = "No hold recorded. Read the run logs."
const fullPushAdvice = "No hold recorded. Fix and push with -o oberth.run=1."
const pushResumeAdvice = "No hold recorded. Fix and push with -o oberth.resume=1 to retry about 1 of 2 steps."

func seedResumeAdvice(f *fixture) stateport.Run {
	r := f.seed(stepmodel.RunFailed)
	nextSnapshot(&r)
	r.Sequence = 1
	r.StartedAt, r.FinishedAt = new(at().Add(-10*time.Minute)), new(at())
	r.Origin.ResumeAvailability = model.ResumeAvailability{UID: r.Origin.NativeUID(), Available: true, Until: at().Add(time.Hour)}
	f.store.native.SeedRun(r)
	seedLateFailureSteps(f, r)
	return r
}

func seedLateFailureSteps(f *fixture, r stateport.Run) {
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{
		{Path: "build", Status: stepmodel.StepPassed, StartedAt: r.StartedAt, FinishedAt: new(at().Add(-2 * time.Minute))},
		{Path: "test", Status: stepmodel.StepFailed, StartedAt: new(at().Add(-2 * time.Minute)), FinishedAt: r.FinishedAt},
	})
}

func (f *fixture) requireResumeAdvice(t *testing.T, a actor.Actor, r stateport.Run, want string) {
	t.Helper()
	before := f.store.Calls()
	page, err := f.s.RunList(t.Context(), a, viewQuery{Repo: r.Repo, Ref: r.Ref, Limit: 1})
	if err != nil || len(page.Runs) != 1 || page.Runs[0].ID != r.ID {
		t.Fatal(page, err)
	}
	if page.Runs[0].Advisory != "" || page.Runs[0].Status != r.Status {
		t.Fatalf("list advice=%q status=%s", page.Runs[0].Advisory, page.Runs[0].Status)
	}
	if f.store.Calls()["Steps"] != before["Steps"] {
		t.Fatal("list loaded steps for advice")
	}
	f.requireDetailResumeAdvice(t, a, r, want)
}

func (f *fixture) requireDetailResumeAdvice(t *testing.T, a actor.Actor, r stateport.Run, want string) {
	t.Helper()
	// The failed step is outside this page; advice uses the complete counts.
	got, err := f.s.RunGet(t.Context(), a, viewQuery{ID: r.ID, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Advisory != want || len(got.Advisory) > 120 || got.Status != r.Status {
		t.Errorf("advisory=%q status=%s; want %q status=%s", got.Advisory, got.Status, want, r.Status)
	}
	if f.store.Calls()["AcceptBatch"] != 0 || len(f.store.native.Audits()) != 0 {
		t.Fatal("advice started work")
	}
}

func TestFailedRunResumeAdviceDefaultBranch(t *testing.T) {
	t.Parallel()
	for _, renamed := range []bool{false, true} {
		for _, a := range []actor.Actor{caller(), admin()} {
			t.Run(fmt.Sprintf("renamed=%t/admin=%t", renamed, a.Admin), func(t *testing.T) {
				f := setup(t)
				r := seedResumeAdvice(f)
				if renamed {
					f.source.Default = func(context.Context, string) (string, error) { return r.Ref, nil }
				} else {
					r.Ref = "refs/heads/main"
					f.store.native.SeedRun(r)
					f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
				}
				want := readLogsAdvice
				if a.Admin {
					want = fullPushAdvice
				}
				f.requireResumeAdvice(t, a, r, want)
			})
		}
	}
}

func TestFailedRunResumeAdviceLatestBranchRun(t *testing.T) {
	t.Parallel()
	for _, status := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunPassed, stepmodel.RunRunning, stepmodel.RunQueued, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			// Newer runs on another branch or repository must not hide this remedy.
			other := r
			other.ID, other.Sequence, other.Ref = "other-branch", 3, "refs/heads/other"
			f.store.native.SeedRun(other)
			other.ID, other.Sequence, other.Ref, other.Repo = "other-repo", 4, r.Ref, "origin/other/repo"
			f.store.native.SeedRun(other)
			f.requireResumeAdvice(t, caller(), r, pushResumeAdvice)
			latest := r
			latest.ID, latest.Sequence, latest.Status = "abcdef02000000000000000000000002", 2, status
			latest.Origin.ResumedFrom, latest.Origin.Assisted = r.ID, true
			f.store.native.SeedRun(latest)
			// Select the old run through a history cursor, so list filtering cannot
			// make it appear latest. Assisted successors count too.
			page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: r.Repo, Ref: r.Ref, Before: latest.ID})
			if err != nil || len(page.Runs) != 1 || page.Runs[0].ID != r.ID || page.Runs[0].Advisory != "" {
				t.Fatal("history retained stale resume advice", page, err)
			}
			got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
			if err != nil || got.Advisory != "" || got.Next == nil || got.Next.Message != "newer run" {
				t.Fatal("superseded run retained resume advice", got.Advisory, err)
			}
		})
	}
}

func TestFailedRunResumeAdviceNeedsFailedStep(t *testing.T) {
	t.Parallel()
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepPending, stepmodel.StepQueued, stepmodel.StepSkipped, stepmodel.StepUnknown} {
		t.Run(string(status), func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			f.requireResumeAdvice(t, caller(), r, pushResumeAdvice)
			f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Status: status}})
			f.requireResumeAdvice(t, caller(), r, readLogsAdvice)
		})
	}
	for _, change := range []string{"no admission", "no workflow", "schedule", "release", "no commit", "tag", "default unavailable"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			switch change {
			case "no admission":
				r.HasAdmission = false
			case "no workflow":
				r.Origin.WorkflowUID = ""
			case "schedule":
				r.Origin.Trigger = model.TriggerSchedule
			case "release":
				r.Release = true
			case "no commit":
				r.CommitSHA = nil
			case "tag":
				r.Ref, r.Origin.Trigger = "refs/tags/check", model.TriggerTag
			case "default unavailable":
				f.source.Default = func(context.Context, string) (string, error) { return "", fmt.Errorf("unavailable") }
			}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
			want := fullPushAdvice
			if change == "tag" || change == "default unavailable" {
				want = readLogsAdvice
			}
			f.requireResumeAdvice(t, caller(), r, want)
		})
	}
}
