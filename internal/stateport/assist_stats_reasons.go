package stateport

import (
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// HoldNotOfferedReason explains a native failure only without prior hold evidence.
func HoldNotOfferedReason(r Run, s stepmodel.RunStep) string {
	// Steps covers recorded cycles beyond the bounded history page.
	if slices.Contains(r.Assistance.Steps, s.Path) || slices.ContainsFunc(r.Assistance.Cycles, func(c model.AssistCycle) bool { return c.Step == s.Path }) {
		return ""
	}
	if s.Status == stepmodel.StepFailed && s.FailureClass == stepmodel.FailureDeadline && observedHoldReason(r, s.Path) == "" {
		return "step timed out"
	}
	return ""
}

func observedHoldReason(r Run, path string) string {
	e := r.Origin.AssistanceExclusion
	if e.Step == path {
		switch e.Reason {
		case model.AssistanceHeld, model.AssistanceHoldExpired:
			return "hold observed without cycle"
		case model.AssistancePodReplaced:
			return "pod replaced; hold not recorded"
		}
	}
	return ""
}

// Missing cycles prove neither a refused offer nor expiry. Explain only the
// durable evidence; a missing receipt must stay distinguishable from a cause.
func unrecordedHoldReason(r Run, path string) string {
	if reason := observedHoldReason(r, path); reason != "" {
		return reason
	}
	for _, s := range r.Steps {
		if s.Path != path {
			continue
		}
		if reason := unrecordedStepHoldReason(s); reason != "" {
			return reason
		}
	}
	if r.Status == stepmodel.RunCancelled {
		return "cancelled; hold not recorded"
	}
	for _, e := range r.Admission.Plan.Entries {
		if e.Path == path && e.HoldArmed {
			return "armed hold not recorded"
		}
	}
	return "hold decision not recorded"
}

func unrecordedStepHoldReason(s stepmodel.RunStep) string {
	if s.Status == stepmodel.StepHeld {
		return "hold observed without cycle"
	}
	if s.Diagnostic != nil && s.Diagnostic.HoldReportUnavailable {
		return "hold report unavailable"
	}
	switch s.DisplayReason {
	case "init container failed", "source delivery failed", "secret delivery failed",
		"image pull failed", "waiting for a node", "quota exceeded",
		"Pod refused by the cluster", "failed before starting":
		return "before hold: " + s.DisplayReason
	}
	if s.FailureClass == stepmodel.FailureCancelled {
		return "cancelled; hold not recorded"
	}
	return ""
}
