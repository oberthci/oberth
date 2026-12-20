package stateport

import (
	"cmp"
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type statsRelease struct {
	intent, acknowledgment AssistStatsAudit
	endCategory, endReason string
	ended                  bool
}

func (r statsRelease) action() AssistStatsAudit {
	if r.acknowledgment.Cycle != nil {
		return r.acknowledgment
	}
	return r.intent
}

func (r statsRelease) reason() (category, reason string) {
	if r.intent.Category != "" {
		return r.intent.Category, r.intent.Reason
	}
	return cmp.Or(r.endCategory, r.acknowledgment.Category), cmp.Or(r.endReason, r.acknowledgment.Reason)
}

func (f AssistStatsRun) statsReleases(ctx context.Context, receipts holdEndReceipts) (map[statsCycleKey]statsRelease, error) {
	releases := map[statsCycleKey]statsRelease{}
	for _, a := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Cycle == nil || a.RefusalReason != "" {
			continue
		}
		key := a.key()
		r := releases[key]
		switch a.Cycle.Operation {
		case "abandon":
			r.intent = categorizedReleaseAudit(r.intent, a)
		case "abandon_ack":
			r.acknowledgment = firstReleaseAudit(r.acknowledgment, a)
		default:
			continue
		}
		releases[key] = r
	}
	for key, end := range receipts.ends {
		if HoldEnding("", end.Outcome, false) == stepmodel.HoldReleased {
			r := releases[key]
			r.endCategory, r.endReason = end.Category, end.Reason
			releases[key] = r
		}
	}
	for key, r := range releases {
		r.ended = HoldEnding("", receipts.ends[key].Outcome, receipts.acknowledgements[key]) == stepmodel.HoldReleased
		releases[key] = r
	}
	return releases, ctx.Err()
}

func categorizedReleaseAudit(old, next AssistStatsAudit) AssistStatsAudit {
	if old.Category == "" && next.Category != "" {
		return next
	}
	if next.Category == "" && old.Category != "" {
		return old
	}
	return firstReleaseAudit(old, next)
}

func firstReleaseAudit(old, next AssistStatsAudit) AssistStatsAudit {
	if old.Cycle == nil || next.ID < old.ID {
		return next
	}
	return old
}

func (a *assistAccumulator) countReleases(releases map[statsCycleKey]statsRelease) {
	for _, r := range releases {
		if !r.ended {
			continue
		}
		a.counts.ReleasedHolds++
		category, reason := r.reason()
		category = cmp.Or(category, "unknown")
		if category == "other" && reason != "" {
			category += ": " + reason
		}
		a.abandonReasons[category]++
	}
}

func applyStatsRelease(record *statsHoldRecord, r statsRelease, includeActions bool) {
	if a := r.action(); includeActions && a.Cycle != nil {
		action := model.AssistStatsHoldAction{Action: "release", At: a.At}
		if a.Participant != nil {
			action.Agent, action.ClientName = a.Participant.Label, a.Participant.ClientName
		}
		record.Actions = append(record.Actions, action)
	}
}
