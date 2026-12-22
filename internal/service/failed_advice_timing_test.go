package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailedAdviceRequiresEveryFailureToStartLate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset time.Duration
		resume bool
	}{
		{"early failure alongside late failure", time.Minute, false},
		{"failure at midpoint", 5 * time.Minute, false},
		{"failure without start", 0, false},
		{"all failures late", 6 * time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			r := seedResumeAdvice(f)
			r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "test"}
			f.store.native.SeedRun(r)
			steps := []stepmodel.RunStep{
				{Path: "build", Status: stepmodel.StepPassed, StartedAt: r.StartedAt, FinishedAt: new(r.StartedAt.Add(time.Minute))},
				{Path: "test", Status: stepmodel.StepFailed, FinishedAt: r.FinishedAt},
				{Path: "check", Status: stepmodel.StepFailed, StartedAt: new(r.StartedAt.Add(8 * time.Minute)), FinishedAt: r.FinishedAt},
				{Path: "publish", Status: stepmodel.StepSkipped},
			}
			if tc.offset != 0 {
				steps[1].StartedAt = new(r.StartedAt.Add(tc.offset))
			}
			f.store.native.SeedSteps(r.ID, steps)
			option, want := "oberth.run=1", "No hold recorded. Fix and push with -o oberth.run=1."
			if tc.resume {
				option, want = "oberth.resume=1", "No hold recorded. Fix and push with -o oberth.resume=1 to retry about 3 of 4 steps."
			}
			detail, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Limit: 1})
			if err != nil || detail.Advisory != want {
				t.Fatalf("advice=%q want %q: %v", detail.Advisory, want, err)
			}
			for _, view := range readNextViews(t, f, r) {
				requireNextAdvice(t, view, "git push oberth HEAD -o "+option)
			}
		})
	}
}
