package stateport

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
)

// RunHoldCounts uses the same offer and attempt rules as the stats cohort.
func RunHoldCounts(ctx context.Context, f AssistStatsRun) (model.HoldCounts, error) {
	a := newAssistAccumulator()
	holds, err := f.recordedHolds(ctx)
	if err != nil {
		return model.HoldCounts{}, err
	}
	if err = a.offers(ctx, f, holds); err != nil {
		return model.HoldCounts{}, err
	}
	resumes, err := a.cycleAudits(ctx, f)
	if err != nil {
		return model.HoldCounts{}, err
	}
	passed := 0
	for _, c := range f.Cycles {
		if _, ok := resumes[statsKey(c)]; ok && c.Outcome == "passed" {
			passed++
			delete(resumes, statsKey(c))
		}
	}
	return model.HoldCounts{Offered: a.counts.HoldsOffered, Opened: a.counts.HoldsPickedUp, ExecPatchOrResume: a.counts.HoldsWithExecPatchOrResume, Resumed: a.counts.HoldsResumed, Passed: passed}, nil
}
