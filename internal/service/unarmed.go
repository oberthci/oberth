package service

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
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
