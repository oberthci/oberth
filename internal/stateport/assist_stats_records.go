package stateport

import (
	"cmp"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

type statsHoldRecord struct {
	model.AssistStatsHold
	claimed, refused, released bool
	releaseID                  int64
	releaseCategory            string
}

func (f AssistStatsRun) statsHoldRecords(holds []model.AssistCycle, passCauses map[statsCycleKey]string, includeActions bool) []model.AssistStatsHold {
	records := make(map[statsCycleKey]*statsHoldRecord, len(holds))
	for _, c := range holds {
		records[statsKey(c)] = &statsHoldRecord{AssistStatsHold: model.AssistStatsHold{
			Step: c.Step, NodeID: c.NodeID, Generation: c.Generation, Outcome: c.Outcome,
			OfferedAt: f.holdStartedAt(c), Actions: []model.AssistStatsHoldAction{},
		}}
	}
	for _, audit := range f.Audits {
		if audit.Cycle != nil {
			if record := records[audit.key()]; record != nil {
				record.observe(audit, includeActions)
			}
		}
	}
	out := make([]model.AssistStatsHold, 0, len(holds))
	for _, c := range holds {
		record := records[statsKey(c)]
		record.Cause = record.outcomeCause(c, passCauses[statsKey(c)])
		slices.SortStableFunc(record.Actions, func(a, b model.AssistStatsHoldAction) int { return a.At.Compare(b.At) })
		out = append(out, record.AssistStatsHold)
	}
	slices.SortFunc(out, func(a, b model.AssistStatsHold) int {
		return cmp.Or(a.OfferedAt.Compare(b.OfferedAt), cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.Generation, b.Generation))
	})
	return out
}

func (r *statsHoldRecord) observe(a AssistStatsAudit, includeActions bool) {
	op := a.Cycle.Operation
	r.Planted = r.Planted || a.Planted
	r.refused = r.refused || a.RefusalReason != ""
	if a.RefusalReason == "" && pickupOperation(a.Cycle) {
		r.OpenedAt = earlierHoldTime(r.OpenedAt, a.At)
	}
	switch op {
	case "claim":
		r.claimed = true
		r.FirstClaimAt = earlierHoldTime(r.FirstClaimAt, a.At)
	case "abandon":
		if !r.released || a.ID < r.releaseID {
			r.released, r.releaseID, r.releaseCategory = true, a.ID, a.Category
		}
	}
	if includeActions && isStatsHoldAction(a) {
		action := model.AssistStatsHoldAction{Action: op, At: a.At, Delivery: a.Delivery, Refused: a.RefusalReason != ""}
		if a.Participant != nil {
			action.Agent, action.ClientName = a.Participant.Label, a.Participant.ClientName
		}
		r.Actions = append(r.Actions, action)
	}
}

func isStatsHoldAction(a AssistStatsAudit) bool {
	switch a.Cycle.Operation {
	case "checkpoint":
		return a.Cycle.Patch != nil
	case "exec", "claim", "pickup", "looked", "resume", "resume_refused", "refusal", "abandon", "told":
		return true
	}
	return false
}

func (r statsHoldRecord) outcomeCause(c model.AssistCycle, passCause string) string {
	switch c.Outcome {
	case "passed":
		return cmp.Or(passCause, "unknown")
	case "abandoned":
		return r.releaseCause()
	case "expired":
		if r.claimed {
			return "expired claimed"
		}
		return "expired unclaimed"
	case "canceled":
		return "run cancelled"
	case "lost":
		return "hold lost"
	}
	if r.refused && (c.Outcome == "unknown" || c.Outcome == "") {
		return "refused"
	}
	return "unknown"
}

func (r statsHoldRecord) releaseCause() string {
	switch r.releaseCategory {
	case "needs-design":
		return "released: needs design"
	case "outside-container":
		return "released: cannot be fixed in a hold"
	case "refused":
		return "refused"
	}
	return "unknown"
}
