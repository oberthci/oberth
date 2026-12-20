package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	end, err := s.claimEnd(h, q)
	if err != nil {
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
	intent.Participant = s.claimParticipant(ctx, current.actor.Identity, q)
	event := s.event(current.run, model.EventRunUpdated, "hold claimed", "claim:"+strconv.FormatInt(current.run.Revision, 10))
	if err = s.c.HoldStore.Assist(ctx, stateport.Action{Actor: current.actor.Identity, Events: []stateport.EventWrite{event}}, intent); err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	if err = s.c.Holds.Pickup(ctx, current.run, h); err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	return s.claimedHoldEnd(ctx, current.run, h, end)
}

func (s *Service) claimEnd(h model.LiveHold, q apicontract.RunHoldClaimArgs) (time.Time, error) {
	if h.Generation != q.HoldGeneration {
		return time.Time{}, publicerr.New(publicerr.Conflict, "hold generation changed", model.HoldRetryRemedy, nil)
	}
	if h.State != "held" || h.AvailabilityUnknown {
		return time.Time{}, publicerr.New(publicerr.Conflict, "hold is not available", model.HoldRetryRemedy, nil)
	}
	end := s.holdEnd(h)
	// An unopened helper replaces its notice window with what it reports an open
	// grants. The claim itself never extends that window again.
	if h.OpenedMS > h.RemainingMS {
		end = s.c.Now().UTC().Add(time.Duration(h.OpenedMS) * time.Millisecond)
	}
	if largest := max(0, int64(end.Sub(s.c.Now())/time.Second)); q.ExpectS != nil && *q.ExpectS > largest {
		return time.Time{}, publicerr.New(publicerr.InvalidInput, "estimate exceeds hold end", fmt.Sprintf("Claim again with an estimate of at most %d seconds.", largest), nil)
	}
	return end, nil
}

func (s *Service) claimParticipant(ctx context.Context, identity string, q apicontract.RunHoldClaimArgs) *model.HoldParticipant {
	p := s.holdParticipant(ctx, identity)
	p.ExpectS, p.Note = q.ExpectS, q.Note
	if q.ExpectS != nil {
		p.ExpectedAt = new(p.At.Add(time.Duration(*q.ExpectS) * time.Second))
	}
	return p
}

// Pickup may replace the unopened notice window. Read its returned clock before
// answering; the estimate never supplies or extends the helper's deadline.
func (s *Service) claimedHoldEnd(ctx context.Context, r stateport.Run, h model.LiveHold, observed time.Time) (apicontract.RunHoldClaimResult, error) {
	holds, err := s.c.Holds.List(ctx, r)
	if err != nil {
		return apicontract.RunHoldClaimResult{}, err
	}
	for _, current := range holds {
		if current.NodeID != h.NodeID || current.PodUID != h.PodUID || current.Generation != h.Generation {
			continue
		}
		observed = s.holdEnd(current)
		break
	}
	return apicontract.RunHoldClaimResult{End: observed, OtherOpenHolds: s.openHoldLine(ctx, r, h.HeldNotice, holds)}, nil
}
