package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// RecordHoldEventDelivery recovers native identity privately from delivered
// journal IDs. Public owned-event answers contain no untrusted native hold data.
func (s *Service) RecordHoldEventDelivery(ctx context.Context, c apicontract.Caller, events []model.AgentEvent, at time.Time) error {
	if c.PassiveRead {
		return nil
	}
	for _, e := range events {
		if e.Kind != string(model.EventRunHeld) || e.ID < 1 {
			continue
		}
		h, ok, err := s.deliveredEventNotice(ctx, c, e)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err = s.RecordHoldDelivery(ctx, c, []model.HeldNotice{h}, at); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) deliveredEventNotice(ctx context.Context, c apicontract.Caller, e model.AgentEvent) (model.HeldNotice, bool, error) {
	var h model.HeldNotice
	a, err := s.allow(ctx, c.Actor, "events_wait")
	if err != nil {
		return h, false, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: e.RunID})
	if err != nil {
		return h, false, err
	}
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHeld}, After: e.ID - 1, Limit: 1, InitialHistory: true})
	if err != nil {
		return h, false, err
	}
	if len(page.Events) != 1 || page.Events[0].ID != e.ID {
		return h, false, nil
	}
	ok := json.Unmarshal(page.Events[0].Data, &h) == nil && h.RunID == r.ID
	return h, ok, nil
}
