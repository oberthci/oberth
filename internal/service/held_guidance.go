package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func heldCommand(r stateport.Run, h model.HeldNotice) model.HeldNotice {
	if h.Generation < 1 {
		return h
	}
	h.RepairRoute = model.HoldRepairRoute(h.PatchOnly)
	step := r.StepNames().StepSelector(h.Step)
	h.FirstCommand = stepmodel.NextCall("run_logs", map[string]any{"id": r.ID, "step": step})
	return h
}

// The journal counts offered holds, including unopened holds and replacement Pods.
func (s *Service) heldGuidance(ctx context.Context, r stateport.Run, h model.HeldNotice) (model.HeldNotice, *model.HeldNotice, error) {
	h = heldCommand(r, h)
	h.Guidance = ""
	query := stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHeld}, Dedupe: "run.held:" + h.Identity(), Limit: 1, InitialHistory: true}
	page, err := s.c.Events.Events(ctx, query)
	if err != nil {
		return h, nil, err
	}
	if _, recorded := heldNoticePage(h, page); recorded != nil {
		// The recorded deadline was the notice window's; a live hold keeps its own clock.
		h.Guidance = recorded.Guidance
		return h, recorded, nil
	}
	if page.LatestID == 0 {
		return h, nil, nil
	}
	// Two prior offers suffice. Fence this read to the identity lookup's snapshot.
	query.Dedupe, query.Limit = "", 2
	query.HeldStep, query.AtOrBefore, query.Through = &h.Step, h.HeldSince, page.LatestID
	page, err = s.c.Events.Events(ctx, query)
	if err != nil {
		return h, nil, err
	}
	if count, _ := heldNoticePage(h, page); count >= 2 {
		h.Guidance = "Find the cause, or release and fix in a commit."
	}
	return h, nil, nil
}

func heldNoticePage(h model.HeldNotice, page model.EventPage) (int, *model.HeldNotice) {
	count := 0
	for _, e := range page.Events {
		var prior model.HeldNotice
		if json.Unmarshal(e.Data, &prior) != nil || prior.RunID != h.RunID || prior.Step != h.Step {
			continue
		}
		if prior.Identity() == h.Identity() {
			return count, &prior
		}
		if !prior.HeldSince.After(h.HeldSince) {
			count++
		}
	}
	return count, nil
}

func (s *Service) noticeHolds(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	holds, err := s.liveHolds(ctx, r)
	if err != nil {
		return nil, err
	}
	if err = s.presentHoldParticipants(ctx, r, holds); err != nil {
		return nil, err
	}
	for i := range holds {
		holds[i].HeldNotice = heldCommand(r, holds[i].HeldNotice)
	}
	for i := range holds {
		if holds[i].Generation < 1 || holds[i].AvailabilityUnknown {
			continue
		}
		var err error
		holds[i].HeldNotice, _, err = s.heldGuidance(ctx, r, holds[i].HeldNotice)
		if err != nil {
			s.c.OnError(fmt.Errorf("read hold guidance for run %s: %w", r.ID, err))
			break
		}
	}
	return s.unendedLiveHolds(ctx, r, holds), nil
}

func (s *Service) unendedLiveHolds(ctx context.Context, r stateport.Run, holds []model.LiveHold) []model.LiveHold {
	current := make([]model.LiveHold, 0, len(holds))
	for i, h := range holds {
		if h.Generation > 0 && !h.AvailabilityUnknown {
			_, hide, err := s.holdEndRecord(ctx, r, h.HeldNotice)
			if err == nil && !hide && !h.ResumeRecorded() {
				hide, err = s.holdResumeRecorded(ctx, r, h.HeldNotice, true)
			}
			if err != nil {
				s.c.OnError(fmt.Errorf("read hold availability for run %s: %w", r.ID, err))
				for _, unknown := range holds[i:] {
					unknown.AvailabilityUnknown, unknown.Actionable = true, false
					current = append(current, unknown)
				}
				return current
			}
			if hide {
				continue
			}
		}
		current = append(current, h)
	}
	return current
}
