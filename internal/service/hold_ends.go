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
	record.HeldNotice = h
	if end.Outcome == stepmodel.HoldReleased && record.ReleaseCategory != "" {
		end.Category, end.Reason = record.ReleaseCategory, record.ReleaseReason
	}
	body, err := stateport.MarshalHoldEnd(end, record, people, s.c.Now().UTC())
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

func (s *Service) readHoldEnds(ctx context.Context, r stateport.Run, after int64, omit func(model.HoldEnd) bool) ([]model.HoldEnd, int64, error) {
	filter := holdEndFilter(r)
	filter.After = after
	out := []model.HoldEnd{}
	for {
		page, err := s.c.Events.Events(ctx, filter)
		if err != nil {
			return nil, after, err
		}
		for _, event := range page.Events {
			var end model.HoldEnd
			if json.Unmarshal(event.Data, &end) != nil || end.RunID != r.ID || omit != nil && omit(end) {
				continue
			}
			s.projectHoldEnd(ctx, r, &end)
			out = append(out, end)
		}
		if omit == nil || len(out) > 0 || !page.HasMore {
			return out, page.NextAfterID, nil
		}
		if filter.Through == 0 {
			filter.Through = page.LatestID
		}
		filter.After = page.NextAfterID
	}
}

// resumedBy reports a hold that identity resumed and was told so. A receipt that
// itself carries the rerun's result followed a lost reply: its caller has no answer
// yet. An earlier refused attempt is no resume, so only the last one counts.
func resumedBy(end model.HoldEnd, identity string) bool {
	if identity == "" || end.Outcome != stepmodel.HoldResumed {
		return false
	}
	var last model.HoldParticipant
	for _, p := range end.Participants {
		if p.Actions["resumed"].After(last.Actions["resumed"]) {
			last = p
		}
	}
	return last.Actor == identity
}

func holdEndFilter(r stateport.Run) stateport.EventFilter {
	return stateport.EventFilter{Repositories: []string{r.Repo}, RunIDs: []string{r.ID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, Limit: 32, InitialHistory: true}
}

// Read only this run's end receipts in bounded pages through the first page's
// journal head. Keep one answer per step even when counters exceed their cap.
func (s *Service) newerStepHoldEnds(ctx context.Context, r stateport.Run, cycles map[string]model.AssistCycle) (map[string]string, map[string]string, error) {
	filter := holdEndFilter(r)
	ends := map[string]string{}
	var causes map[string]string
	for {
		page, err := s.c.Events.Events(ctx, filter)
		if err != nil {
			return nil, nil, err
		}
		for _, event := range page.Events {
			var end model.HoldEnd
			if json.Unmarshal(event.Data, &end) == nil {
				if outcome := stateport.NewerStepHoldEnd(r.ID, cycles, end); outcome != "" {
					ends[end.Step] = outcome
					causes = stateport.RecordStepLossCause(causes, end.Step, outcome, end.Reason)
				}
			}
		}
		if !page.HasMore {
			return ends, causes, nil
		}
		if filter.Through == 0 {
			filter.Through = page.LatestID
		}
		filter.After = page.NextAfterID
	}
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

// The journal acknowledges dispatch immediately. The exact cycle supplies a
// result on later reads without moving the journal cursor or replacing its time.
func (s *Service) projectHoldEnd(ctx context.Context, r stateport.Run, end *model.HoldEnd) {
	end.Outcome = stateport.HoldReceiptOutcome(*end)
	if end.Outcome == stepmodel.HoldResumed {
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: end.HeldNotice}, "")
		cycle, err := s.c.HoldStore.AssistCycle(ctx, q)
		if err == nil && cycle.Sequence > 0 && stateport.HoldEndMatches(cycle, *end, q.Cycle.NativeUID) {
			end.Outcome = stateport.HoldEnding(cycle.Outcome, *end, false)
		}
	}
	end.Step = r.StepNames().StepSelector(end.Step)
}
