package service

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Held appends an immutable observation. It changes neither controls nor outcomes.
func (s *Service) Held(ctx context.Context, h model.HeldNotice) error {
	event, err := s.heldEvent(ctx, h)
	if err != nil {
		return err
	}
	return s.c.Events.RecordEvents(ctx, []stateport.EventWrite{event})
}

func (s *Service) heldEvent(ctx context.Context, h model.HeldNotice) (stateport.EventWrite, error) {
	if h.Generation < 1 || h.HeldSince.IsZero() || (h.SecondsAfterOpen != 0 && !admissioncontract.ValidHoldTTL(h.SecondsAfterOpen)) || h.NodeID == "" || h.PodUID == "" {
		return stateport.EventWrite{}, bad("hold")
	}
	r, err := s.c.Runs.Run(ctx, h.RunID)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	if !r.Origin.AssistRequested {
		return stateport.EventWrite{}, refuse(holdNotRequested)
	}
	h.HeldSince = h.HeldSince.UTC()
	h.OpenBy = h.OpenBy.UTC()
	h, recorded, err := s.heldGuidance(ctx, r, h)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	if recorded != nil {
		h = *recorded
	}
	payload, err := json.Marshal(h)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	event := model.AgentEvent{Kind: string(model.EventRunHeld), At: h.HeldSince, Repo: r.Repo, RunID: r.ID, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Summary: reasonHeld, Data: payload}
	return stateport.EventWrite{Event: event, Dedupe: "run.held:" + h.Identity()}, nil
}
