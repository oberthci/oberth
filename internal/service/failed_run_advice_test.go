package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailedRunAdviceByOutcomeAndTiming(t *testing.T) {
	for _, tc := range []struct {
		name, want, option string
		offset             time.Duration
		exclusion          string
		assisted           bool
	}{
		{"early", "No hold recorded. Fix and push with -o oberth.run=1.", "oberth.run=1", time.Minute, "", false},
		{"midpoint", "No hold recorded. Fix and push with -o oberth.run=1.", "oberth.run=1", 5 * time.Minute, "", false},
		{"late", "No hold recorded. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.", "oberth.resume=1", 8 * time.Minute, "", false},
		{"hold missed", "Hold ended without a resume. Fix and push with -o oberth.run=1.", "oberth.run=1", time.Minute, model.AssistanceHoldExpired, false},
		{"assist failed", "Assisted run failed. Fix and push with -o oberth.run=1.", "oberth.run=1", time.Minute, model.AssistanceHeld, true},
		{"late hold missed", "Hold ended without a resume. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.", "oberth.resume=1", 8 * time.Minute, model.AssistanceHoldExpired, false},
		{"late assist failed", "Assisted run failed. Fix and push with -o oberth.resume=1 to retry about 2 of 3 steps.", "oberth.resume=1", 8 * time.Minute, model.AssistanceHeld, true},
		{"timing missing", "No hold recorded. Fix and push with -o oberth.run=1.", "oberth.run=1", 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			start := at().Add(-10 * time.Minute)
			r.StartedAt, r.FinishedAt = &start, new(at())
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test"}
			r.Origin.HoldExcluded = tc.exclusion != ""
			r.Origin.AssistanceExclusion.Reason = tc.exclusion
			r.Origin.Assisted = tc.assisted
			f.store.native.SeedRun(r)
			steps := []stepmodel.RunStep{
				{Path: "build", Status: stepmodel.StepPassed, StartedAt: &start, FinishedAt: new(start.Add(tc.offset))},
				{Path: "test", Status: stepmodel.StepFailed, FinishedAt: r.FinishedAt},
				{Path: "publish", Status: stepmodel.StepSkipped},
			}
			if tc.offset != 0 {
				steps[1].StartedAt = new(start.Add(tc.offset))
			}
			f.store.native.SeedSteps(r.ID, steps)
			record, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Limit: 1})
			if err != nil || record.Advisory != tc.want {
				t.Fatalf("advice=%q want %q: %v", record.Advisory, tc.want, err)
			}
			requireNextAdvice(t, record.RunSummary, "git push oberth HEAD -o "+tc.option)
			for _, view := range readNextViews(t, f, r) {
				requireNextAdvice(t, view, "git push oberth HEAD -o "+tc.option)
			}
			if f.store.Calls()["AcceptBatch"] != 0 || len(f.store.native.Audits()) != 0 {
				t.Fatal("reading advice started work")
			}
		})
	}
}

func TestFailedAdviceFollowsScopedNext(t *testing.T) {
	t.Run("rejected admission", func(t *testing.T) {
		f := rejectedNextFixture(t)
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil || got.Failed != 0 || got.Advisory != fullPushAdvice {
			t.Fatalf("rejected run: failed=%d advice=%q err=%v", got.Failed, got.Advisory, err)
		}
		requireNextAdvice(t, got.RunSummary, "git push oberth HEAD -o oberth.run=1 # fix and commit first")
	})
	t.Run("promotion", func(t *testing.T) {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		nextSnapshot(&r)
		r.Origin.Trigger = model.TriggerPromotion
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureInfrastructure}
		f.store.native.SeedRun(r)
		if _, err := f.s.PrepareRunRerun(t.Context(), adminCaller(), apicontract.RunRerunArgs{ID: r.ID}); err == nil {
			t.Fatal("promotion unexpectedly rerunnable")
		}
		got, err := f.s.RunGet(t.Context(), admin(), viewQuery{ID: r.ID})
		if err != nil || got.Advisory != "No hold recorded. Read the run logs." {
			t.Fatalf("promotion: advice=%q err=%v", got.Advisory, err)
		}
		requireNextAdvice(t, got.RunSummary, "oberth log "+r.ID)
	})
	t.Run("newer run", func(t *testing.T) {
		f := setup(t)
		r := seedResumeAdvice(f)
		r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
		f.store.native.SeedRun(r)
		newer := r
		newer.ID, newer.Sequence, newer.Status = "abcdef02000000000000000000000002", 2, stepmodel.RunRunning
		f.store.native.SeedRun(newer)
		page, err := f.s.RunList(t.Context(), caller(), viewQuery{Repo: r.Repo, Status: stepmodel.RunFailed})
		if err != nil || len(page.Runs) != 1 {
			t.Fatal(page, err)
		}
		if got := page.Runs[0].Advisory; got != "" {
			t.Fatalf("list advice shadows newer run: %q", got)
		}
		requireNextAdvice(t, page.Runs[0].RunSummary, "oberth run get "+newer.ID+" # newer run")
	})
}

func TestFailedAdviceTerminalWaitUsesRunTiming(t *testing.T) {
	for _, tc := range []struct {
		name     string
		duration time.Duration
		command  string
	}{
		{"early", time.Minute, "git push oberth HEAD -o oberth.run=1"},
		{"late", 8 * time.Minute, "git push oberth HEAD -o oberth.resume=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
			f.store.native.SeedRun(r)
			failureStart := r.StartedAt.Add(tc.duration)
			f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{
				{Path: "build", Status: stepmodel.StepPassed, StartedAt: r.StartedAt, FinishedAt: &failureStart},
				{Path: "test", Status: stepmodel.StepFailed, StartedAt: &failureStart, FinishedAt: r.FinishedAt},
			})
			for _, run := range readNextViews(t, f, r) {
				requireNextAdvice(t, run, tc.command)
			}
		})
	}
}
