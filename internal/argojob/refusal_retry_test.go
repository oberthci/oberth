package argojob

import (
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestInfrastructureOwnerAloneDoesNotProveRerun(t *testing.T) {
	for _, reason := range []string{reasonSource, reasonSecret, reasonBeforeStart, reasonPodRefused, reasonPlatformVolumeLimit, reasonQuota, reasonUnknown} {
		t.Run(reason, func(t *testing.T) {
			rows := []projected{{step: stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureInfrastructure, DisplayReason: reason}}}
			got := primaryFailure(rows)
			if got == nil || got.Class != stepmodel.FailureInfrastructure || got.Retry.Action != stepmodel.RetryNone {
				t.Fatalf("unproven transient failure offers a rerun: %+v", got)
			}
			rows = append(rows, projected{step: stepmodel.RunStep{Path: "other", Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureInfrastructure, DisplayReason: reasonShutdown}})
			if got := primaryFailure(rows); got.Retry.Action != stepmodel.RetryNone {
				t.Fatal("one transient failure granted rerun for a deterministic sibling", got)
			}
		})
	}
	for _, reason := range []string{reasonShutdown, reasonDisrupted, reasonDiskPressure, reasonMemoryPressure, reasonPIDPressure} {
		got := primaryFailure([]projected{{step: stepmodel.RunStep{Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureInfrastructure, DisplayReason: reason}}})
		if got.Retry.Action != stepmodel.RetryRerun {
			t.Fatal("known transient failure lost rerun hint", reason, got)
		}
	}
}
