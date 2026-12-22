package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"time"
)

// ObserveHoldRecord consumes audits in journal order, within one native binding.
func ObserveHoldRecord(record *model.HoldRecord, a HoldAudit, at time.Time, actor string) {
	observeHoldClock(record, a)
	if dispatched, decides := a.resumeDispatch(); decides {
		record.Dispatched = dispatched
	}
	if a.RefusalReason != "" {
		if !a.FoldedRefusal {
			observeHoldRefusal(record, a, at, actor)
		}
		return
	}
	if a.Cycle == nil {
		return
	}
	observeHoldAction(record, a, at, actor)
}

// resumeDispatch reads the last word on a hold's resume: it went out, it was
// refused after that, its reply was lost, or its rerun was seen after all.
func (a HoldAudit) resumeDispatch() (dispatched, decides bool) {
	if a.Cycle == nil || a.Kind != "cycle" {
		return false, false
	}
	switch a.Cycle.Operation {
	case "resume":
		return true, true
	case "resume_refused":
		return false, true
	case "checkpoint":
		return false, a.Cycle.Cause == "dispatch_unknown" && a.Cycle.ExecID == ""
	case "observe":
		return true, a.Cycle.Cause == "dispatch_unknown"
	}
	return false, false
}

func observeHoldAction(record *model.HoldRecord, a HoldAudit, at time.Time, actor string) {
	switch a.Cycle.Operation {
	case "claim":
		if record.ClaimedBy == "" {
			record.ClaimedBy = actor
			if a.Participant != nil && a.Participant.Label != "" {
				record.ClaimedBy = a.Participant.Label
			}
		}
	case "abandon":
		if record.ReleaseCategory == "" && a.Category != "" {
			record.ReleaseCategory, record.ReleaseReason = a.Category, a.Reason
		}
	case "abandon_ack":
		record.ReleaseAcknowledged = true
	case "exec":
		record.ExecCount++
	case "resume":
		if record.ResumedAt == nil {
			record.ResumedAt, record.ResumedBy = new(at), actor
		}
	}
}

func observeHoldClock(record *model.HoldRecord, a HoldAudit) {
	record.PatchOnly = record.PatchOnly || a.PatchOnly
	if !a.OfferedAt.IsZero() && record.OfferedAt.IsZero() {
		record.OfferedAt = a.OfferedAt
	}
	if !a.HeldSince.IsZero() && record.HeldSince.IsZero() {
		record.HeldSince = a.HeldSince
	}
	if !a.OpenBy.IsZero() && record.OpenBy.IsZero() {
		record.OpenBy = a.OpenBy
	}
	if a.TTLSeconds > 0 {
		record.SecondsAfterOpen = a.TTLSeconds
	}
}

func observeHoldRefusal(record *model.HoldRecord, a HoldAudit, at time.Time, actor string) {
	refusal := model.HoldRefusal{HeldNotice: record.HeldNotice, Actor: actor, Reason: a.RefusalReason, At: at}
	refusal.PatchOnly = refusal.PatchOnly || a.PatchOnly
	if a.Participant != nil {
		refusal.Label, refusal.Host = a.Participant.Label, a.Participant.Host
	}
	record.RefusalCount++
	const limit = 128
	if len(record.Refusals) == limit {
		copy(record.Refusals, record.Refusals[1:])
		record.Refusals = record.Refusals[:limit-1]
	}
	record.Refusals = append(record.Refusals, refusal)
}
