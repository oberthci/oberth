package stateport

import "time"

type holdEstimates map[statsCycleKey]map[string]time.Time

// Estimates are compared only with recorded ends. Live overdue claims do not count.
func (a *assistAccumulator) holdClaims(f AssistStatsRun) {
	estimates, ends := holdEstimates{}, map[statsCycleKey]time.Time{}
	for _, v := range f.Audits {
		if v.Cycle == nil {
			continue
		}
		key := statsCycleKey{node: v.NodeID, pod: v.PodUID, generation: v.Cycle.Generation}
		if v.Cycle.Operation == "claim" {
			a.counts.HoldClaims++
			estimates.record(key, v)
		}
	}
	for _, end := range f.HoldEnds {
		key := statsCycleKey{node: end.NodeID, pod: end.PodUID, generation: end.Generation}
		if ends[key].IsZero() || end.At.Before(ends[key]) {
			ends[key] = end.At
		}
	}

	for key, people := range estimates {
		if endedPastEstimate(ends[key], people) {
			a.counts.HoldsEndedOverExpected++
		}
	}
}

func (e holdEstimates) record(key statsCycleKey, v AssistStatsAudit) {
	p := v.Participant
	if p == nil {
		return
	}
	if e[key] == nil {
		e[key] = map[string]time.Time{}
	}
	id := p.Actor + "\x00" + p.Session
	delete(e[key], id)
	if p.ExpectedAt != nil {
		e[key][id] = *p.ExpectedAt
	}
}

func endedPastEstimate(end time.Time, people map[string]time.Time) bool {
	if end.IsZero() {
		return false
	}
	for _, expected := range people {
		if end.After(expected) {
			return true
		}
	}
	return false
}
