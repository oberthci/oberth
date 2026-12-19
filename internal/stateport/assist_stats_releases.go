package stateport

import (
	"cmp"
	"context"

	"github.com/oberthci/oberth/internal/model"
)

type statsRelease struct {
	intent, acknowledgment AssistStatsAudit
	endCategory, endReason string
	ended                  bool
}

func (r statsRelease) action() AssistStatsAudit {
	a := r.intent
	if a.Cycle == nil {
		a = r.acknowledgment
	}
	if r.acknowledgment.Participant != nil {
		a.Participant = r.acknowledgment.Participant
	}
	return a
}

func (r statsRelease) reason() (category, reason string) {
	a := r.action()
	if a.Cycle != nil {
		return a.Category, a.Reason
	}
	return r.endCategory, r.endReason
}

func (f AssistStatsRun) statsReleases(ctx context.Context) (map[statsCycleKey]statsRelease, error) {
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
			r.intent = firstReleaseAudit(r.intent, a)
		case "abandon_ack":
			r.acknowledgment = firstReleaseAudit(r.acknowledgment, a)
			r.ended = true
		default:
			continue
		}
		releases[key] = r
	}
	for _, end := range f.HoldEnds {
		if end.Outcome == "released" {
			key := statsCycleKey{end.NodeID, end.PodUID, f.Run.Origin.NativeUID(), end.Generation}
			r := releases[key]
			r.ended, r.endCategory, r.endReason = true, end.Category, end.Reason
			releases[key] = r
		}
	}
	for _, c := range f.Cycles {
		// Older completed cycles can survive without a release journal.
		key := statsKey(c)
		if _, ok := releases[key]; !ok && c.Outcome == "abandoned" {
			releases[key] = statsRelease{ended: true}
		}
	}
	return releases, ctx.Err()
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
	if r.ended {
		record.Outcome = "abandoned"
	} else if record.Outcome == "abandoned" {
		record.Outcome = "unknown"
	}
	if a := r.action(); includeActions && a.Cycle != nil {
		action := model.AssistStatsHoldAction{Action: "abandon", At: a.At}
		if a.Participant != nil {
			action.Agent, action.ClientName = a.Participant.Label, a.Participant.ClientName
		}
		record.Actions = append(record.Actions, action)
	}
}
