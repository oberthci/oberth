package service

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) currentHoldReadiness(ctx context.Context, r stateport.Run, h model.LiveHold) (model.LiveHold, error) {
	intent := holdCycleIntent(r, h, "")
	release, err := s.c.HoldStore.HoldRelease(ctx, intent)
	if err != nil {
		return h, err
	}
	refusal := stateport.CheckHoldRelease(release)
	if refusal == nil {
		cycle, err := s.c.HoldStore.AssistCycle(ctx, intent)
		if isMissing(err) {
			return h, nil
		}
		if err != nil {
			return h, err
		}
		if cycle.NativeUID != r.Origin.NativeUID() {
			return h, nil
		}
		refusal = stateport.CheckAssistCycleOpen(cycle)
	}
	if refusal != nil {
		h.Actionable = false
		p := publicerr.Classify(refusal)
		h.Reason, h.Remedy, h.Detail = p.Reason(), p.Remedy(), ""
	}
	return h, nil
}
