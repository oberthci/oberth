package stateport

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestAssistStatsAbandonCategoryCountsHoldsOnce(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles[0].Outcome = "abandoned"
	f.Audits[0].Cycle.Operation = "abandon"
	f.Audits[0].Category = "logs"
	first := f.Audits[0]
	first.ID = 1
	later := first
	later.Category = "infra"
	later.ID, later.At = 2, first.At.Add(time.Minute)
	// Repeated intents and the acknowledgement describe the same held generation.
	ack := later
	ack.ID, ack.Category, ack.Cycle = 3, "", new(*later.Cycle)
	ack.Cycle.Operation = "abandon_ack"
	legacyAck := ack
	legacyAck.NodeID, legacyAck.PodUID = "old", "old"
	f.Audits = []AssistStatsAudit{later, first, ack, later, legacyAck}
	f.Cycles = append(f.Cycles, model.AssistCycle{NodeID: "old", PodUID: "old", NativeUID: "native", Generation: 1, Outcome: "abandoned"})
	got, repos := aggregateStats(t, []AssistStatsRun{f})
	for _, counts := range []model.AssistStatsCounts{got, repos[0].AssistStatsCounts} {
		want := []model.AssistReasonCount{{Reason: "logs", Count: 1}, {Reason: "unknown", Count: 1}}
		if counts.ReleasedHolds != 2 || !reflect.DeepEqual(counts.ReleaseReasons, want) {
			t.Fatal("category counts duplicated or missing", counts)
		}
		if counts.Resumes != 0 || counts.ExecSessions != 0 || counts.StepsContinued != 0 {
			t.Fatal("abandon altered resume accounting", counts)
		}
	}
}
