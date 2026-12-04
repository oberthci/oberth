package service

import "github.com/oberthci/oberth/internal/stepmodel"

type releaseStepFailure struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Audit only the catalogue reason, never free-form native output or diagnostics.
func failedReleaseSteps(steps []stepmodel.RunStep) []releaseStepFailure {
	failures := []releaseStepFailure{}
	for _, step := range steps {
		if step.Status == stepmodel.StepFailed {
			failures = append(failures, releaseStepFailure{Path: step.Path, Name: step.Name, Reason: step.DisplayReason})
		}
	}
	return failures
}
