package stateport

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsMissingHoldOutcomesStayUnknown(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunCancelled, stepmodel.RunRunning, stepmodel.RunFailed} {
		t.Run(string(status), func(t *testing.T) {
			f := savedStatsEvidence()
			f.Run.Status, f.Cycles, f.Audits = status, nil, nil
			for _, generation := range []int64{1, 2} {
				f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: HoldAudit{Kind: "offer", NodeID: "node", PodUID: "pod", Cycle: &AssistCycleChange{Operation: "offer", NativeUID: "native", Generation: generation}}})
			}
			got, repos := aggregateStats(t, []AssistStatsRun{f})
			want := []model.AssistReasonCount{{Reason: "outcome unknown", Count: 2}}
			if got.HoldsOffered != 2 || got.HoldsNotPickedUp != 2 || got.CancelledWhileHeld != 0 || !reflect.DeepEqual(got.NotPickedUpReasons, want) || len(repos) != 1 || !reflect.DeepEqual(got, repos[0].AssistStatsCounts) {
				t.Fatalf("run status supplied unrecorded hold outcomes: %+v", got)
			}
		})
	}
}
