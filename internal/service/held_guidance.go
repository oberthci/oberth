package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func heldCommand(r stateport.Run, h model.HeldNotice) model.HeldNotice {
	if h.Generation < 1 {
		return h
	}
	step := r.StepNames().StepSelector(h.Step)
	h.FirstCommand = fmt.Sprintf("oberth log %s %s", publicerr.ShellWord(r.ID), publicerr.ShellWord(step))
	return h
}

// The journal counts offered holds, including unopened holds and replacement Pods.
func (s *Service) heldGuidance(ctx context.Context, r stateport.Run, h model.HeldNotice) (model.HeldNotice, *model.HeldNotice, error) {
	h = heldCommand(r, h)
	h.Guidance = ""
	query := stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHeld}, Dedupe: "run.held:" + heldIdentity(h), Limit: 1, InitialHistory: true}
	page, err := s.c.Events.Events(ctx, query)
	if err != nil {
		return h, nil, err
	}
	if _, recorded := heldNoticePage(h, page); recorded != nil {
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
		if heldIdentity(prior) == heldIdentity(h) {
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
			return holds, nil
		}
	}
	return holds, nil
}
