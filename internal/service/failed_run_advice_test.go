package service_test

import (
	"testing"
	"time"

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
			if f.store.Calls()["AcceptBatch"] != 0 || len(f.store.native.Audits()) != 0 {
				t.Fatal("reading advice started work")
			}
		})
	}
}
