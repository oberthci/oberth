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
	if err = a.resumedCycles(ctx, f, resumes, nil); err != nil {
		return model.HoldCounts{}, err
	}
	c := a.counts
	return model.HoldCounts{Offered: c.HoldsOffered, Opened: c.HoldsPickedUp, ExecPatchOrResume: c.HoldsWithExecPatchOrResume, PatchOrResume: c.HoldsWithPatchOrResume, Resumed: c.HoldsResumed, Passed: c.HoldsPassed}, nil
}
