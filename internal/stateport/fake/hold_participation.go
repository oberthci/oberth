package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldParticipants(_ context.Context, q stateport.HoldAction) ([]model.HoldParticipant, error) {
	people := []model.HoldParticipant{}
	for _, row := range f.Audits() {
		a, ok := bannerAudit(row, q)
		if ok && a.Participant != nil {
			people = stateport.MergeHoldParticipant(people, *a.Participant, a.Cycle.Operation)
		}
	}
	return people, nil
}

func (f *Runs) TellHold(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if q.Participant == nil || !stateport.ValidHoldParticipant(*q.Participant) || q.Cycle == nil || q.Cycle.Operation != "told" || q.Participant.Actor != a.Actor {
		return runProblem(publicerr.InvalidInput)
	}
	return f.movingChange(ctx, "TellHold", nil, func(m *runMemory) error {
		for _, row := range m.audits {
			old, ok := bannerAudit(row, q)
			if ok && old.Cycle.Operation == "told" && old.Participant != nil && old.Participant.Actor == a.Actor && old.Participant.Session == q.Participant.Session {
				return nil
			}
		}
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(q.Audit(""))})
		return nil
	})
}
