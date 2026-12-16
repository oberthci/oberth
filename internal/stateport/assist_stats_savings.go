package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"time"
)

// ParticipantsCoverage reports the earliest loaded participant end receipt.
func ParticipantsCoverage(facts []AssistStatsRun) *time.Time {
	var since *time.Time
	for _, f := range facts {
		for _, end := range f.HoldEnds {
			if len(end.Participants) > 0 && !end.At.IsZero() && (since == nil || end.At.Before(*since)) {
				since = new(end.At)
			}
		}
	}
	return since
}

func (a *assistAccumulator) savedMinutes(f AssistStatsRun, c model.AssistCycle) {
	held := f.holdStartedAt(c)
	if !validSavedTimes(f.Run.StartedAt, held, c.StartedAt) {
		a.counts.MinutesNotRepeatedUnknown++
		return
	}
	if a.counts.MinutesNotRepeated == nil {
		a.counts.MinutesNotRepeated = new(float64)
	}
	*a.counts.MinutesNotRepeated += held.Sub(*f.Run.StartedAt).Minutes()
	a.counts.MinutesNotRepeatedSamples++
}

func (f AssistStatsRun) holdStartedAt(c model.AssistCycle) time.Time {
	var held time.Time
	for _, v := range f.Audits {
		if v.Kind == "offer" && sameStatsHold(v, c) {
			held = earlierHoldTime(held, v.HeldSince)
		}
	}
	for _, end := range f.HoldEnds {
		if end.NodeID == c.NodeID && end.PodUID == c.PodUID && end.Generation == c.Generation {
			held = earlierHoldTime(held, end.HeldSince)
		}
	}
	return held
}

func earlierHoldTime(held, at time.Time) time.Time {
	if !at.IsZero() && (held.IsZero() || at.Before(held)) {
		return at
	}
	return held
}

func sameStatsHold(v AssistStatsAudit, c model.AssistCycle) bool {
	return v.Cycle != nil && (statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}) == statsKey(c)
}

func validSavedTimes(start *time.Time, held, pickup time.Time) bool {
	return start != nil && !start.IsZero() && !held.IsZero() && !held.Before(*start) && !held.After(pickup)
}
