package service

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Keep the line bounded and use only fixed words and validated display IDs.
// Free-form release reasons, participant notes and step names stay out of it.
func (s *Service) watchHoldEnd(ctx context.Context, a actor.Actor, e model.AgentEvent) (string, json.RawMessage) {
	var end model.HoldEnd
	_ = json.Unmarshal(e.Data, &end)
	outcome := stateport.HoldReceiptOutcome(end)
	if r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID}); err == nil && r.Repo == e.Repo && end.RunID == r.ID {
		s.projectHoldEnd(ctx, r, &end)
		outcome = end.Outcome
	}
	end.Step = admissioncontract.StepIdentifier(end.Step)
	outcome = cmp.Or(outcome, "ended")
	step := cmp.Or(end.Step, "unknown")
	line := "Run " + e.RunID + " step " + step + " hold " + outcome
	line += watchHoldEndReason(outcome, end)
	labels := []string{}
	for _, p := range end.Participants {
		if len(labels) == 8 {
			break
		}
		if (model.IssueSession{Agent: p.Label, Host: p.Host}).Valid() {
			labels = append(labels, p.Display())
		}
	}
	if len(labels) > 0 {
		line += "; " + strings.Join(labels, ", ")
	}
	var data json.RawMessage
	if end.Step != "" {
		data, _ = json.Marshal(map[string]string{"step": end.Step})
	}
	return line, data
}

func watchHoldEndReason(outcome string, end model.HoldEnd) string {
	if outcome == stepmodel.HoldReleased && end.Category != "" {
		return "; category " + watchIdentifier(end.Category)
	}
	if outcome == string(stepmodel.StepFailed) && stepmodel.HoldLossReason(end.Reason) {
		return "; " + end.Reason
	}
	return ""
}

func (s *Service) watchStep(ctx context.Context, a actor.Actor, e model.AgentEvent, step string) string {
	if step == "" {
		if r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID}); err == nil && r.Repo == e.Repo {
			step = r.StepNames().StepSelector(step)
		}
	}
	return admissioncontract.StepIdentifier(step)
}

func watchIdentifier(id string) string {
	if id = model.CIFactIdentifier(id, 128); id != "" {
		return id
	}
	return "unknown"
}
