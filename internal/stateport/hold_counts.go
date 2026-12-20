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
	receipts := f.holdEndReceipts()
	if err = a.offers(ctx, f, holds, receipts); err != nil {
		return model.HoldCounts{}, err
	}
	resumes, err := a.cycleAudits(ctx, f)
	if err != nil {
		return model.HoldCounts{}, err
	}
	if err = a.resumedCycles(ctx, f, resumes, statsCycleEvidence{receipts: receipts}); err != nil {
		return model.HoldCounts{}, err
	}
	c := a.counts
	ends, causes := recordedStepEnds(f, receipts)
	return model.HoldCounts{
		Offered: c.HoldsOffered, Opened: c.HoldsOpened, ExecPatchOrResume: c.HoldsWithExecPatchOrResume,
		PatchOrResume: c.HoldsWithPatchOrResume, Resumed: c.HoldsResumed, Passed: c.HoldsPassed,
		Failed: c.HoldsFailed, StepEnds: ends, StepEndCauses: causes,
	}, nil
}

// Keep the journal ending only when it describes the latest recorded hold.
// A cycle of that generation can supply a result after the resume receipt.
func recordedStepEnds(f AssistStatsRun, receipts holdEndReceipts) (map[string]string, map[string]string) {
	latest := map[string]model.AssistCycle{}
	for _, c := range f.Cycles {
		latest[c.Step] = c
	}
	var ends, causes map[string]string
	if len(latest) > 0 || len(f.HoldEnds) > 0 {
		ends = make(map[string]string, len(latest))
	}
	for step, c := range latest {
		ends[step] = receipts.outcome(c)
		causes = RecordStepLossCause(causes, step, ends[step], receipts.matchingEnd(c).Reason)
	}
	for _, end := range f.HoldEnds {
		if outcome := NewerStepHoldEnd(f.Run.ID, latest, end); outcome != "" {
			ends[end.Step] = outcome
			causes = RecordStepLossCause(causes, end.Step, outcome, end.Reason)
		}
	}
	return ends, causes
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
	return HoldEnding("", end, false)
}

func holdEndAfterCycle(end model.HoldEnd, c model.AssistCycle) bool {
	if c.NodeID == end.NodeID && c.PodUID == end.PodUID {
		return end.Generation > c.Generation
	}
	return end.At.After(c.StartedAt)
}

// RecordStepLossCause keeps only a cause for the currently selected ending.
func RecordStepLossCause(causes map[string]string, step, outcome, reason string) map[string]string {
	if outcome != "failed" {
		delete(causes, step)
		return causes
	}
	if causes == nil {
		causes = map[string]string{}
	}
	causes[step] = reason
	return causes
}
