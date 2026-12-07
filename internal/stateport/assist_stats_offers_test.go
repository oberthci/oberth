package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsOfferUnion(t *testing.T) {
	for _, withCycle := range []bool{false, true} {
		f := savedStatsEvidence()
		f.Run.Status = stepmodel.RunFailed
		c := f.Cycles[0]
		c.Outcome = "expired"
		if withCycle {
			f.Cycles = []model.AssistCycle{c}
		} else {
			f.Cycles = nil
		}
		f.Audits = nil
		for _, outcome := range []string{"expired", "", "expired"} {
			f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "offer", Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation, Outcome: outcome}}})
		}
		counts, _ := AggregateAssistStats([]AssistStatsRun{f})
		if counts.HoldsOffered != 1 || counts.ExpiredHolds != 1 || counts.FailedStepsWithoutRecordedHold != 0 || counts.ExecSessions != 0 || counts.Resumes != 0 || counts.PatchesCaptured != 0 || counts.TimeSavedSeconds != nil || counts.HoldToResumeSamples != 0 {
			t.Fatal("receipt/cycle union double counted or fabricated agent work", withCycle, counts)
		}
		assertDistinctOfferIdentities(t, f)

	}
}

func assertDistinctOfferIdentities(t *testing.T, f AssistStatsRun) {
	t.Helper()
	// Each member of the native identity matters to offer deduplication.
	for _, change := range []func(*AssistStatsAudit){
		func(a *AssistStatsAudit) { a.NodeID += "other" },
		func(a *AssistStatsAudit) { a.PodUID += "other" },
		func(a *AssistStatsAudit) { a.Cycle.NativeUID += "other" },
		func(a *AssistStatsAudit) { a.Cycle.Generation++ },
	} {
		a := f.Audits[0]
		copyCycle := *a.Cycle
		a.Cycle = &copyCycle
		change(&a)
		other := f
		other.Audits = append(append([]AssistStatsAudit{}, f.Audits...), a)
		got, _ := AggregateAssistStats([]AssistStatsRun{other})
		if got.HoldsOffered != 2 || got.ExpiredHolds != 2 {
			t.Fatal("distinct offer identity collapsed", got)
		}
	}
}
