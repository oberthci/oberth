package service

import (
	"context"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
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
			return unpickedHold(h), nil
		}
		if err != nil {
			return h, err
		}
		if cycle.NativeUID != r.Origin.NativeUID() {
			return unpickedHold(h), nil
		}
		refusal = stateport.CheckAssistCycleOpen(cycle)
		if stateport.NeedsAssistPickup(cycle) {
			h = unpickedHold(h)
		}
	}
	if refusal != nil {
		h.Actionable = false
		p := publicerr.Classify(refusal)
		h.Reason, h.Remedy, h.Detail = p.Reason(), p.Remedy(), ""
	}
	return h, nil
}

func unpickedHold(h model.LiveHold) model.LiveHold {
	if !h.Actionable || h.State != "held" || h.AvailabilityUnknown || h.Reason != "" && h.Reason != stepmodel.ReasonHeld {
		return h
	}
	seconds := (max(0, h.RemainingMS) + 999) / 1000
	left, unit := seconds, "sec"
	if seconds >= 60 {
		left, unit = (seconds+59)/60, "min"
	}
	h.Reason = fmt.Sprintf("held; not picked up yet, %d %s left", left, unit)
	return h
}
