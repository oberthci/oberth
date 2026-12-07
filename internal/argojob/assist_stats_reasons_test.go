package argojob

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/stepmodel/steptest"
)

func TestAssistStatsBeforeHoldNativeReasons(t *testing.T) {
	// Walk the producer constants: a changed native diagnosis must still reach
	// the saved-evidence classifier, rather than silently becoming a record gap.
	for _, reason := range []string{reasonInit, reasonSource, reasonSecret, reasonImage, reasonNode, reasonQuota, reasonPodRefused, reasonBeforeStart} {
		t.Run(reason, func(t *testing.T) {
			r := stateport.Run{}
			r.Origin.AssistRequested = true
			r.Steps = []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed, DisplayReason: reason}}
			var aggregate stateport.AssistStatsAccumulator
			if _, err := aggregate.Add(t.Context(), []stateport.AssistStatsRun{{Run: r}}); err != nil {
				t.Fatal(err)
			}
			got, _ := aggregate.Result()
			want := "before hold: " + reason
			steptest.AssertReasons(t, want)
			if got.HoldsNotOffered != 0 || got.HoldsOffered != 0 || got.FailedStepsWithoutRecordedHold != 1 || len(got.UnrecordedHoldReasons) != 1 || got.UnrecordedHoldReasons[0].Reason != want || got.UnrecordedHoldReasons[0].Count != 1 {
				t.Fatal("native reason drifted from saved hold classification", reason, got)
			}
		})
	}
}
