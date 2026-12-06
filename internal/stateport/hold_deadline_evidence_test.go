package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldDeadlineEvidencePrecedence(t *testing.T) {
	for _, path := range []string{"build", ""} {
		for _, reason := range []string{model.AssistanceHeld, model.AssistanceHoldExpired, model.AssistancePodReplaced} {
			r := Run{}
			r.Origin.AssistRequested = true
			r.Origin.AssistanceExclusion = model.AssistanceExclusion{Step: path, Reason: reason}
			step := stepmodel.RunStep{Path: path, Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureDeadline}
			r.Steps = []stepmodel.RunStep{step}
			got, _ := AggregateAssistStats([]AssistStatsRun{{Run: r}})
			if got.HoldsNotOffered != 0 || got.FailedStepsWithoutRecordedHold != 1 {
				t.Fatal("hold evidence lost to deadline", path, reason, got)
			}
			if HoldNotOfferedReason(r, step) != "" {
				t.Fatal("hold list classifier disagrees", path, reason)
			}
			step.Path = "other"
			if HoldNotOfferedReason(r, step) != "step timed out" {
				t.Fatal("sibling evidence suppressed deadline", path, reason)
			}
		}
		step := stepmodel.RunStep{Path: path, Status: stepmodel.StepHeld, FailureClass: stepmodel.FailureDeadline}
		if HoldNotOfferedReason(Run{}, step) != "" {
			t.Fatal("held status claimed no offer", path)
		}
	}
}

func TestHoldDeadlineCycleEvidence(t *testing.T) {
	for _, history := range []model.AssistHistory{
		{Cycles: []model.AssistCycle{{Step: "build"}}},
		{Steps: []string{"build"}},
	} {
		r := Run{Assistance: history}
		step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureDeadline}
		if HoldNotOfferedReason(r, step) != "" {
			t.Fatal("recorded cycle lost precedence", history)
		}
		step.Path = "sibling"
		if HoldNotOfferedReason(r, step) != "step timed out" {
			t.Fatal("sibling cycle suppressed deadline", history)
		}
	}
}
