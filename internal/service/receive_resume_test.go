package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPushResumeSelectsLatestInRepositoryAndBranch(t *testing.T) {
	t.Parallel()
	for _, newestStatus := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunPassed, stepmodel.RunRunning, stepmodel.RunQueued, stepmodel.RunCancelled} {
		t.Run(string(newestStatus), func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
			r.Sequence = 1
			f.store.native.SeedRun(r)
			latest := r
			latest.ID = "latest"
			latest.Sequence = 2
			latest.Status = newestStatus
			latest.Origin.ResumedFrom = r.ID
			latest.Origin.Assisted = true
			latest.Origin.ResumeUID = latest.Origin.WorkflowUID
			latest.Origin.ResumeAvailability = model.ResumeAvailability{UID: latest.Origin.NativeUID(), Available: true, Until: at().Add(time.Hour)}
			f.store.native.SeedRun(latest)
			f.store.native.SeedSteps(latest.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
			other := latest
			other.ID = "other-repo"
			other.Repo = "origin/other/repo"
			other.Sequence = 3
			f.store.native.SeedRun(other)
			other.ID = "other-branch"
			other.Repo = repository
			other.Ref = "refs/heads/other"
			other.Sequence = 4
			f.store.native.SeedRun(other)
			f.c.Git = resumeGit{f.c.Git, true}
			f.restart(t)
			e := update()
			e.Resume = true
			e.Run = false
			d, err := f.s.Decide(t.Context(), e)
			if err != nil || d.Action != "run" {
				t.Fatal(d, err)
			}
			if newestStatus == stepmodel.RunFailed {
				if d.Resume == nil || d.Resume.ID != "latest" || d.ResumeReason != "" {
					t.Fatal("wrong predecessor", d)
				}
			} else {
				want := map[stepmodel.RunStatus]string{
					stepmodel.RunPassed:    "no failed latest run; full run",
					stepmodel.RunRunning:   "latest run still running; full run",
					stepmodel.RunQueued:    "latest run still queued; full run",
					stepmodel.RunCancelled: "latest run cancelled; full run",
				}[newestStatus]
				if d.Resume != nil || d.ResumeReason != want {
					t.Fatalf("resume=%v receipt reason=%q, want %q", d.Resume != nil, d.ResumeReason, want)
				}
			}
		})
	}
}
func TestPushResumeEligibilityFallsBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		change    func(*stateport.Run)
		unrelated bool
	}{
		{name: "no run"},
		{name: "schedule", change: func(r *stateport.Run) { r.Origin.Trigger = model.TriggerSchedule }},
		{name: "entry", change: func(r *stateport.Run) { r.Origin.ScheduleEntry = "nightly" }},
		{name: "release", change: func(r *stateport.Run) { r.Release = true }},
		{name: "default owner", change: func(r *stateport.Run) { r.Origin.AssistDefault = true; r.Origin.Actor = "other" }},
		{name: "unrelated", unrelated: true},
		{name: "same commit", change: func(r *stateport.Run) { r.CommitSHA = new(head); r.ObjectSHA = head }},
		{name: "no commit", change: func(r *stateport.Run) { r.CommitSHA = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			if tc.name != "no run" {
				r := f.seed(stepmodel.RunFailed)
				r.CommitSHA = new(strings.Repeat("b", 40))
				r.ObjectSHA = *r.CommitSHA
				if tc.change != nil {
					tc.change(&r)
				}
				f.store.native.SeedRun(r)
			}
			f.c.Git = resumeGit{f.c.Git, !tc.unrelated}
			f.restart(t)
			e := update()
			e.Resume = true
			e.Run = true
			d, err := f.s.Decide(t.Context(), e)
			if err != nil || d.Resume != nil || d.Action != "run" || d.ResumeReason == "" || len(d.ResumeReason) > 40 {
				t.Fatal(d, err)
			}
		})
	}
}
func TestPushResumeTagAndDefaultBranchUseFullRun(t *testing.T) {
	t.Parallel()
	for _, ref := range []string{"refs/tags/check", "refs/heads/main"} {
		f := setup(t)
		e := update()
		e.Actor = admin()
		e.Resume = true
		e.Run = true
		e.Ref = ref
		d, err := f.s.Decide(t.Context(), e)
		if err != nil || d.Resume != nil || d.ResumeReason == "" || len(d.ResumeReason) > 40 || d.Action != "run" {
			t.Fatal(d, err)
		}
	}
}

func TestFailedBranchViewAdvisesOnePushWithoutEffects(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := seedResumeAdvice(f)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || got.Advisory != pushResumeAdvice || len(got.Advisory) > 120 {
		t.Fatal(got, err)
	}
	if f.store.Calls()["AcceptBatch"] != 0 || len(f.store.native.Audits()) != 0 {
		t.Fatal("advice started work")
	}
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunCancelled, stepmodel.RunRunning} {
		r.Status = status
		f.store.native.SeedRun(r)
		got, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
		if err != nil || strings.Contains(got.Advisory, "oberth.resume") {
			t.Fatal("advice changed other status", got, err)
		}
	}
}

func TestPushOwnershipExtensionKeepsGitResume(t *testing.T) {
	f := setup(t)
	r := seedResumeAdvice(f)
	r.CommitSHA, r.ObjectSHA = new(strings.Repeat("b", 40)), strings.Repeat("b", 40)
	r.Origin.Actor = "other-worker"
	r.Origin.AssistDefault = false
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
	f.c.Git = resumeGit{f.c.Git, true}
	f.restart(t)
	e := update()
	e.Actor.Scope = []string{":push", repository}
	e.Resume = true
	e.Run = false
	f.store.Actors[e.Actor.Fingerprint] = e.Actor
	d, err := f.s.Decide(t.Context(), e)
	if err != nil || d.Resume == nil || d.Resume.ID != r.ID {
		t.Fatal("existing Git resume changed", d, err)
	}
}
