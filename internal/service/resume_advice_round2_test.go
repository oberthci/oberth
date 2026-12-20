package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Decode the private durable representation alongside the existing origin.
// Released origins without an observation must fail closed.
func resumeObservation(t *testing.T, r *stateport.Run, fact model.ResumeAvailability) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"resume_availability": fact})
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &r.Origin); err != nil {
		t.Fatal(err)
	}
}

func TestResumeAdviceCurrentAvailability(t *testing.T) {
	for _, scenario := range []string{"unknown", "expired", "margin ended", "unavailable", "other workflow", "available"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			r.Origin.ResumeAvailability = model.ResumeAvailability{}
			uid, available, until := r.Origin.NativeUID(), true, at().Add(time.Hour)
			switch scenario {
			case "expired":
				until = at().Add(-25 * time.Hour)
			case "margin ended":
				until = at().Add(-time.Nanosecond)
			case "unavailable":
				available = false
			case "other workflow":
				uid = "other"
			}
			if scenario != "unknown" {
				resumeObservation(t, &r, model.ResumeAvailability{UID: uid, Available: available, Until: until})
			}
			f.store.native.SeedRun(r)
			seedLateFailureSteps(f, r)
			want := fullPushAdvice
			if scenario == "available" {
				want = pushResumeAdvice
			}
			f.requireResumeAdvice(t, caller(), r, want)
		})
	}
}

func TestResumeAdvicePushPermission(t *testing.T) {
	for _, scenario := range []string{"archived", "unknown policy", "different owner", "allowed"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			resumeObservation(t, &r, model.ResumeAvailability{UID: r.Origin.NativeUID(), Available: true, Until: at().Add(time.Hour)})
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			if scenario == "different owner" {
				r.Origin.AssistDefault, r.Origin.Actor = true, "other"
			}
			f.store.native.SeedRun(r)
			seedLateFailureSteps(f, r)
			if scenario == "archived" {
				f.archiveRepository(t, r.Repo)
			}
			if scenario == "unknown policy" {
				f.store.PolicyError = fixtureProblem()
			}
			want := readLogsAdvice
			switch scenario {
			case "allowed":
				want = pushResumeAdvice
			case "different owner":
				want = fullPushAdvice
			}
			f.requireResumeAdvice(t, caller(), r, want)
		})
	}
}

func TestResumeAdviceLatestLookupOnce(t *testing.T) {
	f := setup(t)
	r := seedResumeAdvice(f)
	resumeObservation(t, &r, model.ResumeAvailability{UID: r.Origin.NativeUID(), Available: true, Until: at().Add(time.Hour)})
	for i := 1; i <= 200; i++ {
		r.Sequence = int64(i)
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		if i > 1 {
			r.ID = fmt.Sprintf("%032x", i)
		}
		f.store.native.SeedRun(r)
		seedLateFailureSteps(f, r)
	}
	before := f.store.Calls()
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: r.Repo, Ref: r.Ref, Limit: 200})
	if err != nil || len(page.Runs) != 200 {
		t.Fatal(len(page.Runs), err)
	}
	for i, row := range page.Runs {
		wantID := fmt.Sprintf("%032x", 200-i)
		if i == 199 {
			wantID = runID
		}
		if row.ID != wantID || row.Advisory != "" {
			t.Fatal(i, row.ID, row.Advisory)
		}
	}
	after := f.store.Calls()
	if calls := after["Runs"] - before["Runs"]; calls != 1 {
		t.Fatalf("Runs calls=%d, want one latest lookup", calls)
	}
	if calls := after["ReadRunList"] - before["ReadRunList"]; calls != 1 {
		t.Fatalf("ReadRunList calls=%d, want one page", calls)
	}
	if after["Steps"] != before["Steps"] {
		t.Fatal("list loaded steps")
	}
}

func TestRunListAdviceNeverReadsForge(t *testing.T) {
	for _, kind := range []string{"author", "infrastructure", "passed"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			resumeObservation(t, &r, model.ResumeAvailability{UID: r.Origin.NativeUID(), Available: true, Until: at().Add(time.Hour)})
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			if kind == "infrastructure" {
				r.Failure.Class = stepmodel.FailureInfrastructure
			}
			if kind == "passed" {
				r.Status, r.Failure = stepmodel.RunPassed, nil
			}
			f.store.native.SeedRun(r)
			forge := 0
			f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
				forge++
				return gitport.Ref{}, fixtureProblem()
			}
			f.source.File = func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
				forge++
				return gitport.Ref{}, gitport.File{}, fixtureProblem()
			}
			f.moving.Remote = func(context.Context, string, string) (gitport.Ref, error) {
				forge++
				return gitport.Ref{}, fixtureProblem()
			}
			for _, q := range []viewQuery{{Repo: r.Repo}, {Repo: r.Repo, Latest: true}, {Repo: r.Repo, Status: stepmodel.RunFailed}} {
				if _, err := f.s.RunList(t.Context(), caller(), q); err != nil {
					t.Fatal(err)
				}
			}
			if forge != 0 {
				t.Fatalf("run list made %d forge calls", forge)
			}
		})
	}
}

func TestPushResumeUsesObservedAvailability(t *testing.T) {
	for _, scenario := range []string{"available", "unknown", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			r.CommitSHA = new("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
			r.ObjectSHA = *r.CommitSHA
			if scenario == "unknown" {
				r.Origin.ResumeAvailability = model.ResumeAvailability{}
			}
			if scenario == "expired" {
				r.Origin.ResumeAvailability.Until = at().Add(-time.Hour)
			}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "test", Status: stepmodel.StepFailed}})
			f.c.Git = resumeGit{f.c.Git, true}
			f.restart(t)
			q := update()
			q.Resume = true
			d, err := f.s.Decide(t.Context(), q)
			if err != nil {
				t.Fatal(err)
			}
			if (d.Resume != nil) != (scenario == "available") {
				t.Fatal(scenario, d)
			}
		})
	}
}

func TestResumeAdviceExpiredHold(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	h.State, h.Actionable, h.RemainingMS = "expired", false, 0
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ReconcileHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	nextSnapshot(&r)
	r.Status, r.FinishedAt = stepmodel.RunFailed, new(at())
	r.Origin.HoldExcluded = true
	r.Origin.AssistanceExclusion.Reason = model.AssistanceHoldExpired
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: h.Step, Status: stepmodel.StepFailed}})
	f.requireResumeAdvice(t, caller(), r, "Hold ended without a resume. Fix and push with -o oberth.run=1.")
}
