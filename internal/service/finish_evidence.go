package service

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// finishingRun routes terminal intents with the same evidence rule as Finish.
// The store recomputes the mark in its finishing transaction.
func (s *Service) finishingRun(ctx context.Context, id string) (stateport.Run, error) {
	r, err := s.c.Runs.Run(ctx, id)
	if err != nil || r.Origin.HasAssistance() {
		return r, err
	}
	if r.Assistance.Count > 0 {
		r.Origin.Assisted = true
		return r, nil
	}
	held, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{id}, Kinds: []model.EventKind{model.EventRunHeld}, Limit: 1})
	if err != nil {
		return r, err
	}
	if len(held.Events) > 0 {
		r.Origin.HoldExcluded = true
		return r, nil
	}
	for _, entry := range r.Admission.Plan.Entries {
		if !entry.HoldArmed {
			continue
		}
		nodes, err := s.c.Runs.Nodes(ctx, id)
		if err != nil {
			return r, err
		}
		r.Origin.HoldExcluded = stateport.ArmedStepMayHaveHeld(r.Admission.Plan, nodes)
		break
	}
	return r, nil
}
