package service

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func unarmedSteps(r stateport.Run) []model.UnarmedStep {
	if !r.Origin.AssistRequested {
		return nil
	}
	var out []model.UnarmedStep
	for _, entry := range r.Admission.Plan.Entries {
		if reason := entry.UnarmedReason(); reason != "" {
			out = append(out, model.UnarmedStep{Step: r.StepNames().StepSelector(entry.Path), Name: entry.Name, Reason: reason})
		}
	}
	return out
}

func authorCommitFailure(r stateport.Run) bool {
	for _, e := range r.Admission.Plan.Entries {
		if e.HoldRefusal != admissioncontract.HoldAuthorCommit {
			continue
		}
		// The root step of a one-template workflow has the empty path; only a failed step counts.
		if r.Failure != nil && r.Failure.Step == e.Path && (e.Path != "" || r.Failed > 0) {
			return true
		}
		for _, step := range r.Steps {
			if step.Path == e.Path && step.Status == stepmodel.StepFailed {
				return true
			}
		}
	}
	return false
}
