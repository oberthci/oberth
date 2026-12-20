package service

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Snapshot holds are observations at the journal boundary, never action authority.
func (s *Service) eventOpenHolds(ctx context.Context, a actor.Actor, q eventQuery, result *apicontract.EventResult) error {
	result.OpenHolds = []model.AgentEvent{}
	filter := stateport.RunFilter{Repositories: q.repositories, Actor: a.Identity, HoldCandidatesOnly: true}
	return s.walkLiveRuns(ctx, filter, func(r stateport.Run, live holdSnapshot) (bool, error) {
		if !holdWatchScope(q, r) {
			return false, nil
		}
		if _, err := s.resolveRepo(ctx, a, r.Repo); err != nil {
			return false, err
		}
		holds := s.unendedLiveHolds(ctx, r, live.holds)
		if live.err != nil && !slices.ContainsFunc(holds, func(h model.LiveHold) bool { return h.AvailabilityUnknown }) {
			holds = append(holds, model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID}, AvailabilityUnknown: true})
		}
		for _, h := range holds {
			if h.ResumeRecorded() || h.Reason == model.HoldClosedReason || h.Reason == model.HoldReleasedReason {
				continue
			}
			if !h.AvailabilityUnknown && !h.BoundTo(r.ID) {
				continue
			}
			e := s.snapshotHoldEvent(ctx, a, r, &h)
			e.ID = result.NextAfterID
			result.OpenHolds = append(result.OpenHolds, e)
			if !h.AvailabilityUnknown {
				result.OpenHoldDeliveries = append(result.OpenHoldDeliveries, h.HeldNotice)
			}
		}
		return false, nil
	})
}

func (s *Service) eventSnapshot(ctx context.Context, a actor.Actor, q eventQuery) (apicontract.EventResult, error) {
	page, err := s.eventsSince(ctx, a, q)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	result := apicontract.EventResult{EventPage: page}
	if q.Future && q.Own && (len(q.Kinds) == 0 || slices.Contains(q.Kinds, model.EventRunHeld)) {
		err = s.eventOpenHolds(ctx, a, q, &result)
	}
	if err == nil {
		err = s.confirmEventScope(ctx, a, q)
	}
	return result, err
}

func (s *Service) snapshotHoldEvent(ctx context.Context, a actor.Actor, r stateport.Run, h *model.LiveHold) model.AgentEvent {
	if !h.AvailabilityUnknown {
		notice, recorded, err := s.heldGuidance(ctx, r, h.Notice())
		if err != nil {
			h.AvailabilityUnknown = true
		} else {
			h.HeldNotice = notice
			if recorded != nil {
				h.OpenBy, h.HoldDeadline = recorded.OpenBy, recorded.HoldDeadline
			}
		}
	}
	data, _ := json.Marshal(h.Notice())
	e := model.AgentEvent{RunID: r.ID, Repo: r.Repo, Ref: r.Ref, Kind: "run.held", Data: data}
	if h.AvailabilityUnknown {
		e.Summary = "hold state unknown; read run state"
		e.NextCommand = stepmodel.NextCall("run_get", map[string]any{"id": r.ID})
		data := map[string]any{"availability_unknown": true, "node_id": watchIdentifier(h.NodeID)}
		if h.NodeID != "" || h.Step != "" {
			data["step"] = s.watchStep(ctx, a, e, h.Step)
		}
		e.Data, _ = json.Marshal(data)
	} else {
		s.projectWatchEvent(ctx, a, &e, false)
	}
	return e
}
