package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"time"
)

func initialObservationState(a actor.Actor) observationState {
	return observationState{Scope: slices.Clone(a.Scope), Admin: a.Admin}
}
func observationTimeout(seconds, maximum int) (time.Duration, error) {
	if seconds == 0 {
		seconds = maximum
	}
	if seconds < 1 || seconds > maximum {
		return 0, bad("timeout_s")
	}
	return time.Duration(seconds) * time.Second, nil
}

func (s *Service) registerEventObservation(ctx context.Context, c apicontract.Caller, raw json.RawMessage) (observationState, time.Duration, error) {
	a := c.Actor
	state := initialObservationState(a)
	if err := json.Unmarshal(raw, &state.Events); err != nil {
		return state, 0, err
	}
	q := eventsInput(state.Events)
	q.agent = c.Agent
	q.RunIDs = state.Events.RunIDs
	_, q, err := s.prepareEvents(ctx, a, q, "events_wait")
	if err != nil {
		return state, 0, err
	}
	state.Events.Repos, state.Events.RunIDs = q.Repos, q.RunIDs
	state.Cursor = q.After
	if q.Future {
		page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: q.repositories, Upstreams: issueEventUpstreams(a, q), Limit: 1})
		if err != nil {
			return state, 0, err
		}
		state.Cursor = page.LatestID
	}
	if q.Snapshot {
		q.After = state.Cursor
		snapshot, err := s.eventSnapshot(ctx, a, q)
		if err != nil {
			return state, 0, err
		}
		state.EventSnapshot = &snapshot
	}
	timeout, err := observationTimeout(state.Events.TimeoutS, 600)
	return state, timeout, err
}

func (s *Service) registerPromotionObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, raw json.RawMessage) (observationState, time.Duration, error) {
	state := initialObservationState(a)
	var q apicontract.PromoteStatusArgs
	if err := json.Unmarshal(raw, &q); err != nil {
		return state, 0, err
	}
	p, err := s.visiblePromotion(ctx, a, q.ID)
	if err != nil {
		return state, 0, err
	}
	v.Repo, v.Target = p.Repo, p.ID
	timeout, err := observationTimeout(q.TimeoutS, 86400)
	return state, timeout, err
}

func (s *Service) registerRunObservation(ctx context.Context, a actor.Actor, v *stateport.ObservationRecord, raw json.RawMessage) (observationState, time.Duration, error) {
	state := initialObservationState(a)
	q, until, after, seconds, err := observationRunQuery(v.Tool, raw)
	if err != nil {
		return state, 0, err
	}
	scope, err := s.repositoryScope(ctx, a)
	if err != nil {
		return state, 0, err
	}
	page, err := s.c.Events.Events(ctx, stateport.EventFilter{Repositories: scope, Limit: 1})
	if err != nil {
		return state, 0, err
	}
	q.Action = v.Tool
	q, r, err := s.observationRun(ctx, a, q)
	if missingCommitRun(err) && q.Repo != "" {
		v.Repo, state.CommitSHA, state.CommitTrigger, state.Until = q.Repo, commitRevision(q), q.Trigger, until
		timeout, err := observationTimeout(seconds, 86400)
		return state, timeout, err
	}
	if err != nil {
		return state, 0, err
	}
	until = runWaitUntil(a, r, v.Tool, until)
	if err := validateTaskWaitMode(until, q.HoldEndCursor, after); err != nil {
		return state, 0, err
	}
	state.EndCursor = q.HoldEndCursor
	v.Repo, v.Target, state.Until = r.Repo, r.ID, until
	if until == "any" {
		state.Cursor = page.LatestID
		state.Baseline, err = observationBaseline(r)
		if err != nil {
			return state, 0, err
		}
	}
	var pending map[string]bool
	state.Saved, pending, state.Incomplete = s.observedLiveHolds(ctx, r, until == "any")
	if after != "" {
		state, err = s.inheritObservation(ctx, a, *v, holdContinuation{State: state, ID: after, Pending: pending})
		if err != nil {
			return state, 0, err
		}
	}
	timeout, err := observationTimeout(seconds, 86400)
	return state, timeout, err
}

func validateTaskWaitMode(until string, cursor int64, after string) error {
	if cursor > 0 && until != "held" {
		return publicerr.New(publicerr.InvalidInput, "hold_end_cursor requires a held Task wait.",
			"Set until to held to use the cursor, or omit hold_end_cursor.", nil)
	}
	return validateHeldContinuation(until, "after_task", after != "")
}

func (s *Service) observationRun(ctx context.Context, a actor.Actor, q runQuery) (runQuery, stateport.Run, error) {
	if q.Action == "commit_wait" {
		var err error
		q, err = s.commitQuery(ctx, a, q)
		if err != nil {
			return q, stateport.Run{}, err
		}
		r, err := s.commitRun(ctx, a, q)
		return q, r, err
	}
	r, err := s.resolveRun(ctx, a, q)
	return q, r, err
}

func observationBaseline(r stateport.Run) ([32]byte, error) {
	data, err := json.Marshal(stateport.RunState{RunSummary: r.RunSummary, Revision: r.Revision})
	return sha256.Sum256(data), err
}
