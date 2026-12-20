package fake

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldParticipants(_ context.Context, q stateport.HoldAction) ([]model.HoldParticipant, error) {
	return memoryHoldParticipants(f.Audits(), q), nil
}

func memoryHoldParticipants(audits []model.AuditAction, q stateport.HoldAction) []model.HoldParticipant {
	people := []model.HoldParticipant{}
	for _, row := range audits {
		a, ok := bannerAudit(row, q)
		if ok && a.Participant != nil {
			people = stateport.MergeHoldParticipant(people, *a.Participant, a.Cycle.Operation)
		}
	}
	return people
}

func (f *Runs) TellHold(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if !stateport.ValidHoldObservation(q, a.Actor) {
		return runProblem(publicerr.InvalidInput)
	}
	return f.movingChange(ctx, "TellHold", nil, func(m *runMemory) error {
		for _, row := range m.audits {
			old, ok := bannerAudit(row, q)
			if ok && old.Cycle.Operation == q.Cycle.Operation && old.Delivery == q.Delivery && old.Participant != nil &&
				old.Participant.ClientName == q.Participant.ClientName &&
				stateport.SameHoldParticipantReceipt(*old.Participant, *q.Participant) && slices.Equal(old.Participant.ToldVia, q.Participant.ToldVia) {
				return nil
			}
		}
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(q.Audit(""))})
		return nil
	})
}
