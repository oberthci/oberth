package service

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) holdEndEvent(ctx context.Context, r stateport.Run, q stateport.HoldAction, end model.HoldEnd) (stateport.EventWrite, error) {
	record, err := s.c.HoldStore.HoldRecord(ctx, q)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	h := record.HeldNotice
	if h.HeldSince.IsZero() {
		h.HeldSince = q.HeldSince
	}
	if h.OpenBy.IsZero() {
		h.OpenBy = q.OpenBy
	}
	end.Refusals, end.RefusalCount = record.Refusals, record.RefusalCount
	if record.SecondsAfterOpen > 0 {
		end.SecondsAfterOpen = new(record.SecondsAfterOpen)
	}
	e, ended, err := s.holdEndRecord(ctx, r, h)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	if ended {
		return e, nil
	}
	e.Event.Summary = "hold " + end.Outcome
	people, err := s.c.HoldStore.HoldParticipants(ctx, q)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	if q.Participant != nil {
		people = stateport.MergeHoldParticipant(people, *q.Participant, q.Cycle.Operation)
	}
	for i := range people {
		people[i].Session = ""
	}
	end.HeldNotice, end.At, end.Participants = h, s.c.Now().UTC(), people
	body, err := marshalHoldEnd(end)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	e.Event.Data = body
	return e, nil
}

// holdEndRecord uses the writer's exact generation identity, independently of wait acknowledgments.
func (s *Service) holdEndRecord(ctx context.Context, r stateport.Run, h model.HeldNotice) (stateport.EventWrite, bool, error) {
	e := s.event(r, model.EventRunHoldEnded, "", "")
	e.Dedupe = h.EndEventKey()
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Dedupe: e.Dedupe, Limit: 1, InitialHistory: true})
	if err != nil {
		return e, false, err
	}
	if len(page.Events) == 0 {
		return e, false, nil
	}
	e.Event = page.Events[0]
	return e, true, nil
}

func (s *Service) expiredHoldEvent(ctx context.Context, r stateport.Run, h model.LiveHold) error {
	e, err := s.holdEndEvent(ctx, r, holdCycleIntent(r, h, "finish"), model.HoldEnd{Outcome: stepmodel.HoldExpired, Reason: h.ClockReason})
	if err != nil {
		return err
	}
	return s.c.Events.RecordEvents(ctx, []stateport.EventWrite{e})
}

func (s *Service) readHoldEnds(ctx context.Context, r stateport.Run, after int64) ([]model.HoldEnd, int64, error) {
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, After: after, Limit: 32, InitialHistory: true})
	if err != nil {
		return nil, after, err
	}
	out := []model.HoldEnd{}
	for _, event := range page.Events {
		var end model.HoldEnd
		if json.Unmarshal(event.Data, &end) == nil && end.RunID == r.ID {
			s.projectHoldEnd(ctx, r, &end)
			out = append(out, end)
		}
	}
	return out, page.NextAfterID, nil
}

func (s *Service) recordResumedEnd(ctx context.Context, r stateport.Run, q stateport.HoldAction) error {
	release, err := s.acquire(ctx, "hold:"+r.ID)
	if err != nil {
		return err
	}
	defer release()
	event, err := s.holdEndEvent(ctx, r, q, model.HoldEnd{Outcome: stepmodel.HoldResumed})
	if err != nil {
		return err
	}
	return s.c.Events.RecordEvents(ctx, []stateport.EventWrite{event})
}

func holdEndContains(ends []model.HoldEnd, h model.HeldNotice) bool {
	return slices.ContainsFunc(ends, func(end model.HoldEnd) bool {
		return end.RunID == h.RunID && end.ContinuationKey() == h.ContinuationKey()
	})
}

// Keep the newest refusal details that fit the event, with the exact total.
// The complete refusal journal remains in the generation's audits.
func marshalHoldEnd(end model.HoldEnd) ([]byte, error) {
	for {
		body, err := json.Marshal(end)
		if err != nil || len(body) <= model.MaxEventDataBytes || len(end.Refusals) == 0 {
			return body, err
		}
		end.Refusals = end.Refusals[1:]
	}
}

// The journal acknowledges dispatch immediately. The exact cycle supplies a
// result on later reads without moving the journal cursor or replacing its time.
func (s *Service) projectHoldEnd(ctx context.Context, r stateport.Run, end *model.HoldEnd) {
	end.Outcome = stepmodel.HoldEndOutcome(end.Outcome)
	if end.Outcome == stepmodel.HoldResumed {
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: end.HeldNotice}, "")
		cycle, err := s.c.HoldStore.AssistCycle(ctx, q)
		if err == nil && cycle.Sequence > 0 && cycle.NativeUID == q.Cycle.NativeUID && cycle.Step == end.Step {
			switch result := stepmodel.HoldEndOutcome(cycle.Outcome); result {
			case stepmodel.HoldResumedPassed, stepmodel.HoldResumedFailed, stepmodel.HoldCancelled:
				end.Outcome = result
			}
		}
	}
	end.Step = r.StepNames().StepSelector(end.Step)
}
