package service

import (
	"context"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func holdCallerContext(ctx context.Context, c apicontract.Caller) context.Context {
	p := model.HoldParticipant{Actor: c.Actor.Identity, Label: c.Agent, Host: c.Host, Session: c.LeaseSession, ClientName: c.ClientName}
	if c.PassiveRead {
		p.Actor = ""
	}
	return stateport.WithHoldParticipant(ctx, p)
}

// Standalone calls may declare a participant. Bridge calls use the booked label.
func holdAgentCaller(c apicontract.Caller, agent string) (apicontract.Caller, error) {
	if agent == "" || c.AgentLease.ID != "" && agent == c.Agent {
		return c, nil
	}
	if c.AgentLease.ID != "" {
		return c, refuse(forbidden)
	}
	if !(model.IssueSession{Agent: agent}).Valid() {
		return c, bad("agent")
	}
	c.Agent = agent
	return c, nil
}

func (s *Service) holdParticipant(ctx context.Context, identity string) *model.HoldParticipant {
	p := stateport.HoldParticipant(ctx)
	p.Actor, p.At = identity, s.c.Now().UTC()
	return &p
}

func holdReader(ctx context.Context, identity string) model.HoldCaller {
	p := stateport.HoldParticipant(ctx)
	return model.HoldCaller{Actor: identity, Label: p.Label, Host: p.Host}
}

// End is an observation of the helper's current clock, not a server deadline.
// The helper reports it as OpenBy under whichever clock applies, opened or not.
func (s *Service) holdEnd(h model.LiveHold) time.Time {
	if !h.OpenBy.IsZero() {
		return h.OpenBy
	}
	return s.c.Now().UTC().Add(time.Duration(max(0, h.RemainingMS)) * time.Millisecond)
}

func (s *Service) presentHoldParticipants(ctx context.Context, r stateport.Run, holds []model.LiveHold) error {
	for i := range holds {
		h := &holds[i]
		if !heldStepBinding(r.ID, *h) || h.Reason == model.HoldReleasedReason || h.Reason == model.HoldClosedReason {
			continue
		}
		q := holdCycleIntent(r, *h, "pickup")
		record, err := s.c.HoldStore.HoldRecord(ctx, q)
		if err != nil {
			return err
		}
		h.Refusals, h.RefusalCount = record.Refusals, record.RefusalCount
		people, err := s.c.HoldStore.HoldParticipants(ctx, q)
		if err != nil {
			return err
		}
		stateport.ObserveHoldSessions(ctx, people)
		for i := range people {
			people[i].Session = ""
		}
		h.Participants, h.End = people, s.holdEnd(*h)
		waiting, err := s.holdWatcher(ctx, r, false)
		if err != nil {
			return err
		}
		h.HoldReason = publicHoldReason(s.c.Now(), h, waiting)
	}
	return nil
}

// The public observation already provides End and each participant's EndedAt.
func publicHoldReason(now time.Time, h *model.LiveHold, waiting bool) string {
	reason := model.HoldReason(now, h.End, h.Participants, waiting)
	for _, participant := range h.Participants {
		if participant.EndedAt != nil {
			reason = strings.ReplaceAll(reason, " session ended "+participant.EndedAt.UTC().Format("15:04"), " session ended")
		}
	}
	return strings.TrimSuffix(reason, "; ends "+h.End.UTC().Format("15:04")+" UTC")
}

// RecordHoldDelivery is called by the transport only after a complete answer
// write. A returned value alone never proves that an agent was told.
func (s *Service) RecordHoldDelivery(ctx context.Context, c apicontract.Caller, notices []model.HeldNotice, at time.Time) error {
	if c.PassiveRead {
		return nil
	}
	ctx = holdCallerContext(ctx, c)
	delivery := c.HoldDelivery
	if delivery == "" {
		delivery = model.HoldToldWait
		if c.ChannelWatch {
			delivery = "notice"
		}
	}
	via := delivery
	if c.ChannelWatch {
		// The bridge received the reply. A journal acknowledgment records a
		// separate receipt after the bridge has written the host notification.
		via = model.HoldToldChannel
	}
	for _, h := range notices {
		a, err := s.allow(ctx, c.Actor, "run_wait")
		if err != nil {
			return err
		}
		r, err := s.resolveRun(ctx, a, runQuery{ID: h.RunID, View: true})
		if err != nil {
			return err
		}
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: h}, "told")
		q.Participant = s.holdParticipant(ctx, a.Identity)
		q.Participant.At = at.UTC()
		q.Delivery = delivery
		q.Participant.ToldVia = []string{via}
		if err = s.c.HoldStore.TellHold(ctx, stateport.Action{Actor: a.Identity}, q); err != nil {
			return err
		}
	}
	return nil
}
