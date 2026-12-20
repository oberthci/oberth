package service

import (
	"context"
	"encoding/json"
	"slices"
	"time"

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

func (s *Service) holdResumeRecorded(ctx context.Context, r stateport.Run, h model.HeldNotice) (bool, error) {
	if h.Generation < 1 || h.RunID != r.ID || r.Origin.NativeUID() == "" {
		return false, nil
	}
	record, err := s.c.HoldStore.HoldRecord(ctx, holdCycleIntent(r, model.LiveHold{HeldNotice: h}, ""))
	return record.ResumedAt != nil, err
}

// Historical notices keep their identity after a resume intent, without
// presenting the opening time or actionable flag as a current observation.
func (s *Service) historicalHold(ctx context.Context, r stateport.Run, h model.HeldNotice) model.HeldNotice {
	recorded, err := s.holdResumeRecorded(ctx, r, h)
	if err != nil {
		s.c.OnError(err)
	}
	if recorded || err != nil {
		h.Actionable = false
		h.OpenBy, h.HoldDeadline = time.Time{}, time.Time{}
		h.Reason = model.HoldResumeRecordedReason
		if err != nil {
			h.Reason = model.HoldAvailabilityUnknownReason
		}
	}
	return h
}

func (s *Service) journalHoldAvailability(ctx context.Context, r stateport.Run, h model.HeldNotice) model.HeldNotice {
	history := s.historicalHold(ctx, r, h)
	if !h.Actionable || history.Reason != model.HoldResumeRecordedReason {
		return history
	}
	rows, err := s.liveHolds(ctx, r)
	if err != nil {
		return history
	}
	for _, row := range s.unendedLiveHolds(ctx, r, rows) {
		if verifiedHoldNotice(r.ID, h, row) {
			return row.Notice()
		}
	}
	return history
}

func verifiedHoldNotice(run string, h model.HeldNotice, row model.LiveHold) bool {
	return row.ContinuationKey() == h.ContinuationKey() && row.BoundTo(run) && row.State == "held" && row.Actionable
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

// resumedBy reports an end its reader caused and was told of. A receipt that
// carries the rerun result itself followed a lost reply: it names no such reader.
func resumedBy(end model.HoldEnd, reader model.HoldCaller) bool {
	return end.Answered != nil && end.Answered.Is(reader)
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

func (s *Service) recordResumedEnd(ctx context.Context, r stateport.Run, q stateport.HoldAction, identity string) error {
	release, err := s.acquire(ctx, "hold:"+r.ID)
	if err != nil {
		return err
	}
	defer release()
	event, err := s.holdEndEvent(ctx, r, q, model.HoldEnd{Outcome: stepmodel.HoldResumed, Answered: new(holdReader(ctx, identity))})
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
	end.Outcome, end.Answered = stateport.HoldReceiptOutcome(*end), nil
	if end.Outcome == stepmodel.HoldResumed {
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: end.HeldNotice}, "")
		cycle, err := s.c.HoldStore.AssistCycle(ctx, q)
		if err == nil && cycle.Sequence > 0 && stateport.HoldEndMatches(cycle, *end, q.Cycle.NativeUID) {
			end.Outcome = stateport.HoldEnding(cycle.Outcome, *end, false)
		}
	}
	end.Step = r.StepNames().StepSelector(end.Step)
}
