package stateport

import (
	"cmp"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type statsHoldRecord struct {
	model.AssistStatsHold
	claimed, refused bool
}

type statsHoldOutcomes struct {
	releases   map[statsCycleKey]statsRelease
	passCauses map[statsCycleKey]string
	receipts   holdEndReceipts
}

func (f AssistStatsRun) statsHoldRecords(holds []model.AssistCycle, outcomes statsHoldOutcomes, includeActions bool) []model.AssistStatsHold {
	records := make(map[statsCycleKey]*statsHoldRecord, len(holds))
	for _, c := range holds {
		records[statsKey(c)] = &statsHoldRecord{AssistStatsHold: model.AssistStatsHold{
			Step: c.Step, NodeID: c.NodeID, Generation: c.Generation, Outcome: statsHoldOutcome(c, outcomes.receipts),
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
		key := statsKey(c)
		record := records[key]
		release := outcomes.releases[key]
		applyStatsRelease(record, release, includeActions)
		category, releaseReason := release.reason()
		record.Cause = record.outcomeCause(category, releaseReason, outcomes.passCauses[key], outcomes.receipts.matchingEnd(c).Reason)
		slices.SortStableFunc(record.Actions, func(a, b model.AssistStatsHoldAction) int { return a.At.Compare(b.At) })
		out = append(out, record.AssistStatsHold)
	}
	slices.SortFunc(out, func(a, b model.AssistStatsHold) int {
		return cmp.Or(a.OfferedAt.Compare(b.OfferedAt), cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.Generation, b.Generation))
	})
	return out
}

func statsHoldOutcome(c model.AssistCycle, receipts holdEndReceipts) string {
	if outcome := receipts.counted(c); outcome != "" {
		return outcome
	}
	switch c.Outcome {
	case "open", stepmodel.HoldOpened:
		return stepmodel.HoldOpened
	case "lost":
		return "lost"
	default:
		return "unknown"
	}
}

func (r *statsHoldRecord) observe(a AssistStatsAudit, includeActions bool) {
	op := a.Cycle.Operation
	r.Planted = r.Planted || a.Planted
	r.refused = r.refused || a.RefusalReason != ""
	if a.RefusalReason == "" && pickupOperation(a.Cycle) {
		r.OpenedAt = earlierHoldTime(r.OpenedAt, a.At)
	}
	if op == "claim" {
		r.claimed = true
		r.FirstClaimAt = earlierHoldTime(r.FirstClaimAt, a.At)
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
	case "exec", "claim", "pickup", "looked", "resume", "resume_refused", "refusal", "told":
		return true
	}
	return false
}

func (r statsHoldRecord) outcomeCause(category, releaseReason, passCause, reason string) string {
	switch r.Outcome {
	case stepmodel.HoldResumedPassed:
		return cmp.Or(passCause, "unknown")
	case stepmodel.HoldResumedFailed:
		return stepmodel.ReasonResumedFailed
	case stepmodel.HoldReleased:
		return releaseCause(category, releaseReason)
	case stepmodel.HoldExpired:
		if r.claimed {
			return "expired claimed"
		}
		return "expired unclaimed"
	case stepmodel.HoldCancelled:
		return "run cancelled"
	case string(stepmodel.StepFailed):
		return reason
	case "lost":
		return "hold lost"
	}
	if r.refused && (r.Outcome == "unknown" || r.Outcome == "") {
		return "refused"
	}
	return "unknown"
}

func releaseCause(category, reason string) string {
	switch category {
	case "needs-design":
		return "released: needs design"
	case "outside-container":
		return "released: cannot be fixed in a hold"
	case "refused":
		return "refused"
	case "other":
		return "released: " + cmp.Or(reason, category)
	}
	if category != "" {
		return "released: " + category
	}
	return "unknown"
}
