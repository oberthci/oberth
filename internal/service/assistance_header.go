package service

import (
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func assistanceHeader(record apicontract.RunRecord, unknown bool) model.AssistanceExclusion {
	if !terminal(record.Status) && record.DisplayReason == stepmodel.ReasonHeld {
		for _, hold := range record.Holds {
			if hold.Actionable && !hold.AvailabilityUnknown {
				return model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: hold.Step}
			}
		}
	}
	if record.AssistanceExclusion.Reason == model.AssistanceHeld && !heldHeaderCurrent(record, unknown) {
		return model.AssistanceExclusion{}
	}
	return assistanceExclusionWithStepName(record)
}

func assistanceExclusionWithStepName(record apicontract.RunRecord) model.AssistanceExclusion {
	cause := record.AssistanceExclusion
	if cause.Reason != "" && cause.Step != "" {
		for _, step := range record.Steps {
			if step.Path == cause.Step && step.Name != "" {
				cause.Step = step.Name
				return cause
			}
		}
		if strings.ContainsAny(cause.Step, "[]") {
			cause.Step = model.AssistanceUnknownStep
		}
	}
	return cause
}

func heldHeaderCurrent(record apicontract.RunRecord, unknown bool) bool {
	if terminal(record.Status) {
		return false
	}
	if unknown {
		return true
	}
	return slices.ContainsFunc(record.Holds, func(hold model.LiveHold) bool {
		return hold.State == "held" && hold.Reason != model.HoldClosedReason && !omittedReleasedHold(hold)
	})
}
