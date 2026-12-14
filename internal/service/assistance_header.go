package service

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) holdNameSteps(ctx context.Context, r stateport.Run, live holdSnapshot) (stateport.Run, error) {
	if r.Steps != nil || terminal(r.Status) || !live.present() {
		return r, nil
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	r.Steps = steps
	return r, err
}

func nameRecordHolds(r stateport.Run, record *apicontract.RunRecord, unknown, hideSteps bool) {
	display := *record
	display.Steps = r.Steps
	record.AssistanceHeader = assistanceHeader(display, unknown)
	record.Holds = namedHolds(r, record.Holds)
	names := r.StepNames()
	if record.AssistanceHeader.Reason != "" {
		record.AssistanceHeader.Step = names.StepSelector(record.AssistanceHeader.Step)
	}
	if hideSteps {
		record.Steps = nil
	}
}

func assistanceHeader(record apicontract.RunRecord, unknown bool) model.AssistanceExclusion {
	if record.Status == stepmodel.RunCancelled && record.AssistanceExclusion.Reason == model.AssistanceHoldUnknown {
		return model.AssistanceExclusion{}
	}
	if !terminal(record.Status) && record.DisplayReason == stepmodel.ReasonHeld {
		for _, hold := range record.Holds {
			if hold.Actionable && !hold.AvailabilityUnknown {
				header := model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: hold.Step}
				if name := assistanceStepName(record, hold.Step); name != hold.Step {
					header.StepName = name
				}
				return header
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
		cause.Step = assistanceStepName(record, cause.Step)
	}
	return cause
}

func assistanceStepName(record apicontract.RunRecord, path string) string {
	for _, step := range record.Steps {
		if step.Path == path && step.Name != "" {
			return step.Name
		}
	}
	if strings.ContainsAny(path, "[]") {
		return model.AssistanceUnknownStep
	}
	return path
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
