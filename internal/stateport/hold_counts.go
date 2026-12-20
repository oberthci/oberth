package stateport

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RunHoldCounts uses the same offer and attempt rules as the stats cohort.
func RunHoldCounts(ctx context.Context, f AssistStatsRun) (model.HoldCounts, error) {
	a := newAssistAccumulator()
	holds, err := f.recordedHolds(ctx)
	if err != nil {
		return model.HoldCounts{}, err
	}
	receipts := f.holdEndReceipts()
	if err = a.offers(ctx, f, holds, receipts); err != nil {
		return model.HoldCounts{}, err
	}
	resumes, err := a.cycleAudits(ctx, f, receipts)
	if err != nil {
		return model.HoldCounts{}, err
	}
	passed, failed := 0, 0
	for _, c := range f.Cycles {
		if _, ok := resumes[statsKey(c)]; !ok {
			continue
		}
		switch receipts.outcome(c) {
		case stepmodel.HoldResumedPassed:
			passed++
		case stepmodel.HoldResumedFailed:
			failed++
		}
		delete(resumes, statsKey(c))
	}
	return model.HoldCounts{Offered: a.counts.HoldsOffered, Opened: a.counts.HoldsOpened, StepEnds: recordedStepEnds(f, receipts), ExecPatchOrResume: a.counts.HoldsWithExecPatchOrResume, Resumed: a.counts.HoldsResumed, Passed: passed, Failed: failed}, nil
}

// Keep the journal ending only when it describes the latest recorded hold.
// A cycle of that generation can supply a result after the resume receipt.
func recordedStepEnds(f AssistStatsRun, receipts holdEndReceipts) map[string]string {
	latest := map[string]model.AssistCycle{}
	for _, c := range f.Cycles {
		latest[c.Step] = c
	}
	ends := map[string]string{}
	for step, c := range latest {
		ends[step] = receipts.outcome(c)
	}
	for _, end := range f.HoldEnds {
		if outcome := NewerStepHoldEnd(f.Run.ID, latest, end); outcome != "" {
			ends[end.Step] = outcome
		}
	}
	return ends
}

// NewerStepHoldEnd projects a journal ending that has no cycle for its step
// or supersedes that step's latest cycle. Exact-cycle receipts are resolved
// separately because they can include a later resume result.
func NewerStepHoldEnd(runID string, latest map[string]model.AssistCycle, end model.HoldEnd) string {
	if end.RunID != runID {
		return ""
	}
	if c, ok := latest[end.Step]; ok && !holdEndAfterCycle(end, c) {
		return ""
	}
	return HoldEnding("", end.Outcome, false)
}

func holdEndAfterCycle(end model.HoldEnd, c model.AssistCycle) bool {
	if c.NodeID == end.NodeID && c.PodUID == end.PodUID {
		return end.Generation > c.Generation
	}
	return end.At.After(c.StartedAt)
}
