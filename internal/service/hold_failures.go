package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) failedHoldRows(ctx context.Context, r stateport.Run, rows []model.LiveHold) ([]model.LiveHold, error) {
	if !r.Origin.AssistRequested {
		return rows, nil
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(steps, func(step stepmodel.RunStep) bool { return stateport.HoldNotOfferedReason(r, step) != "" }) {
		return rows, nil
	}
	r.Assistance, err = s.c.HoldStore.AssistHistory(ctx, r.ID, 0, 1)
	if err != nil {
		return nil, err
	}
	for _, step := range steps {
		reason := stateport.HoldNotOfferedReason(r, step)
		if reason == "" || slices.ContainsFunc(rows, func(h model.LiveHold) bool { return h.Step == step.Path }) {
			continue
		}
		rows = append(rows, model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, Step: step.Path}, Reason: reason})
	}
	return rows, nil
}
