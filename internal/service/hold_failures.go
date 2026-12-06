package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) failedHoldRows(ctx context.Context, r stateport.Run, rows []model.LiveHold) ([]model.LiveHold, error) {
	if !r.Origin.AssistRequested {
		return rows, nil
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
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
