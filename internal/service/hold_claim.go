package service

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunHoldClaim(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldClaimArgs) (apicontract.Call[apicontract.RunHoldClaimResult], error) {
	r, err := s.prepareHold(ctx, c, q.ID, "run_hold_exec")
	if err != nil {
		return nil, err
	}
	if q.PodUID != nil {
		if *q.PodUID == "" {
			return nil, bad("pod_uid")
		}
		q.PodUID = new(*q.PodUID)
	}
	if c.AgentLease.Source == "channel" {
		if r.actor.Identity != r.run.Origin.Actor {
			return nil, refuse(forbidden)
		}
		if !channelClaim(r.run.ID, q) {
			return nil, bad("claim")
		}
	}
	if c, err = holdAgentCaller(c, q.Agent); err != nil {
		return nil, err
	}
	if !validHoldClaim(q) {
		return nil, bad("claim")
	}
	if q.ExpectS != nil {
		q.ExpectS = new(*q.ExpectS)
	}
	return bounded(func(ctx context.Context) (apicontract.RunHoldClaimResult, error) {
		return s.claimHold(holdCallerContext(ctx, c), r, q)
	}), nil
}

// Channel replies cannot change deadlines, labels or test statistics.
func channelClaim(run string, q apicontract.RunHoldClaimArgs) bool {
	return q.ID == run && q.PodUID != nil && strings.TrimSpace(q.Note) != "" && q.Agent == "" && !q.Planted && q.ExpectS == nil
}

func validHoldClaim(q apicontract.RunHoldClaimArgs) bool {
	return q.Step != "" && q.HoldGeneration > 0 && (q.ExpectS == nil || *q.ExpectS >= 0) && utf8.ValidString(q.Note) && utf8.RuneCountInString(q.Note) <= 80 && strings.IndexFunc(q.Note, unicode.IsControl) < 0
}

func (s *Service) claimHold(ctx context.Context, request holdRequest, q apicontract.RunHoldClaimArgs) (apicontract.RunHoldClaimResult, error) {
	release, err := s.acquire(ctx, "hold:"+request.run.ID)
	if err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	defer release()
	current, err := s.prepareHold(ctx, apicontract.Caller{Actor: request.actor}, request.run.ID, "run_hold_exec")
	if err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	h, err := s.selectedHold(ctx, current.run, q.Step)
	if err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	if err := checkHoldClaim(h, q); err != nil {
		return apicontract.RunHoldClaimResult{}, s.recordHoldRefusal(ctx, stateport.Action{Actor: current.actor.Identity}, holdRefusal(current.run, h), err)
	}
	if err = s.ReconcileHold(ctx, h); err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	current.run, err = s.c.Runs.Run(ctx, current.run.ID)
	if err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	intent := holdCycleIntent(current.run, h, "claim")
	intent.Planted = q.Planted
	q.ExpectS = s.claimEstimate(h, q.ExpectS)
	intent.Participant = s.claimParticipant(ctx, current.actor.Identity, q)
	event := s.event(current.run, model.EventRunUpdated, "hold claimed", "claim:"+strconv.FormatInt(current.run.Revision, 10))
	if err = s.c.HoldStore.Assist(ctx, stateport.Action{Actor: current.actor.Identity, Events: []stateport.EventWrite{event}}, intent); err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	end, err := s.c.Holds.Pickup(ctx, current.run, h, q.ExpectS)
	if err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	return apicontract.RunHoldClaimResult{End: end, OtherOpenHolds: s.otherOpenHolds(ctx, current.run, h.HeldNotice)}, nil
}

func checkHoldClaim(h model.LiveHold, q apicontract.RunHoldClaimArgs) error {
	if h.Generation != q.HoldGeneration {
		return publicerr.New(publicerr.Conflict, "hold generation changed", model.HoldRetryRemedy, nil)
	}
	if q.PodUID != nil && *q.PodUID != h.PodUID {
		return publicerr.New(publicerr.Conflict, "hold pod changed", model.HoldRetryRemedy, nil)
	}
	if h.State != "held" || h.AvailabilityUnknown {
		return publicerr.New(publicerr.Conflict, "hold is not available", model.HoldRetryRemedy, nil)
	}
	return nil
}

// claimEstimate shortens an estimate to what the helper grants for it, so the
// record shows the same end as the answer.
func (s *Service) claimEstimate(h model.LiveHold, expect *int64) *int64 {
	if expect == nil {
		return nil
	}
	largest := min(h.SecondsAfterOpen, int64(admissioncontract.MaxHoldTTL/time.Second))
	switch {
	case h.OpenedMS > h.RemainingMS:
		largest = min(largest, h.OpenedMS/1000)
	case h.ClockReason == "native deadline", h.ClockReason == "4h hold cap":
		largest = min(largest, max(0, int64(s.holdEnd(h).Sub(s.c.Now())/time.Second)))
	}
	return new(min(*expect, largest))
}

func (s *Service) claimParticipant(ctx context.Context, identity string, q apicontract.RunHoldClaimArgs) *model.HoldParticipant {
	p := s.holdParticipant(ctx, identity)
	p.ExpectS, p.Note = q.ExpectS, q.Note
	if q.ExpectS != nil {
		p.ExpectedAt = new(p.At.Add(time.Duration(*q.ExpectS) * time.Second))
	}
	return p
}
