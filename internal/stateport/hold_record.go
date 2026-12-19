package stateport

import (
	"cmp"
	"github.com/oberthci/oberth/internal/model"
	"time"
)

// ObserveHoldRecord consumes audits in journal order, within one native binding.
func ObserveHoldRecord(record *model.HoldRecord, a HoldAudit, at time.Time, actor string) {
	if !a.HeldSince.IsZero() && record.HeldSince.IsZero() {
		record.HeldSince = a.HeldSince
	}
	if !a.OpenBy.IsZero() && record.OpenBy.IsZero() {
		record.OpenBy = a.OpenBy
	}
	if a.TTLSeconds > 0 {
		record.SecondsAfterOpen = a.TTLSeconds
	}
	if a.RefusalReason != "" {
		observeHoldRefusal(record, a, at, actor)
		return
	}
	if a.Cycle == nil {
		return
	}
	switch a.Cycle.Operation {
	case "abandon":
		if record.ReleaseReason == "" {
			record.ReleaseReason = cmp.Or(a.Reason, a.Category)
		}
	case "exec":
		record.ExecCount++
	case "resume":
		if record.ResumedAt == nil {
			record.ResumedAt, record.ResumedBy = new(at), actor
		}
	}
}

func observeHoldRefusal(record *model.HoldRecord, a HoldAudit, at time.Time, actor string) {
	refusal := model.HoldRefusal{HeldNotice: record.HeldNotice, Actor: actor, Reason: a.RefusalReason, At: at}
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
