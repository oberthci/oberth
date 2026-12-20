package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type holdWatch struct {
	actor   actor.Actor
	query   eventQuery
	until   time.Time
	session string
}

func (s *Service) watchHolds(ctx context.Context, a actor.Actor, q eventQuery, timeout time.Duration) func() {
	if stateport.HoldParticipant(ctx).Actor == "" {
		return func() {}
	}
	id := rand.Text()
	if timeout == 0 {
		timeout = 24 * time.Hour
	}
	s.mu.Lock()
	if s.holdWatches == nil {
		s.holdWatches = map[string]holdWatch{}
	}
	s.holdWatches[id] = holdWatch{a, q, s.c.Now().Add(timeout), stateport.HoldParticipant(ctx).Session}
	s.mu.Unlock()
	return func() { s.mu.Lock(); delete(s.holdWatches, id); s.mu.Unlock() }
}

// HoldListened tells the native observer, when it first sees a hold, whether an
// agent who can claim waits for this run's holds. Only then does a held run pause (#2618).
func (s *Service) HoldListened(ctx context.Context, id string) (bool, error) {
	r, err := s.c.Runs.Run(ctx, id)
	if err != nil {
		return false, err
	}
	return s.holdWatcher(ctx, r, true)
}

func (s *Service) holdWatcher(ctx context.Context, r stateport.Run, requireClaim bool) (bool, error) {
	for _, w := range s.liveHoldWatches() {
		if s.matchesHoldWatch(ctx, w, r, requireClaim) {
			return true, nil
		}
	}
	store, ok := s.c.Events.(stateport.ObservationStore)
	if !ok {
		return false, nil
	}
	rows, err := store.ActiveHoldObservations(ctx, s.c.Now())
	if err != nil {
		return false, err
	}
	for _, v := range rows {
		var state observationState
		if json.Unmarshal(v.State, &state) != nil || state.Watcher.PassiveRead {
			continue
		}
		q := eventsInput(state.Events)
		q.RunIDs = state.Events.RunIDs
		if v.Tool == "run_wait" {
			q.RunIDs = []string{v.Target}
		}
		if s.authorizeObservation(ctx, state.Watcher.Actor, v, state) != nil {
			continue
		}
		if s.matchesHoldWatch(ctx, holdWatch{state.Watcher.Actor, q, v.Deadline, state.Watcher.LeaseSession}, r, requireClaim) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) matchesHoldWatch(ctx context.Context, w holdWatch, r stateport.Run, requireClaim bool) bool {
	if w.session != "" {
		lock := model.IssueLock{SessionRef: w.session}
		stateport.ObserveIssueSession(ctx, &lock)
		if lock.EndedAt != nil {
			return false
		}
	}
	action := "run_wait"
	if requireClaim {
		action = "run_hold_exec" // same authority as PrepareRunHoldClaim
	}
	a, err := s.allow(ctx, w.actor, action)
	if err != nil || !a.CanTouchRepository(r.Repo) || (w.query.Own && r.Origin.Actor != a.Identity) {
		return false
	}
	return holdWatchScope(w.query, r) && (!requireClaim || holdToolPolicy(a, r) == nil)
}

func (s *Service) liveHoldWatches() []holdWatch {
	var watches []holdWatch
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, w := range s.holdWatches {
		if !s.c.Now().Before(w.until) {
			delete(s.holdWatches, id)
		} else {
			watches = append(watches, w)
		}
	}
	return watches
}

func holdWatchScope(q eventQuery, r stateport.Run) bool {
	if len(q.RunIDs) > 0 && !slices.Contains(q.RunIDs, r.ID) {
		return false
	}
	if len(q.Repos) > 0 && !slices.Contains(q.Repos, r.Repo) {
		return false
	}
	if len(q.Kinds) > 0 && !slices.Contains(q.Kinds, model.EventRunHeld) {
		return false
	}
	return holdWatchRef(q.RefsGlob, r.Ref)
}

func holdWatchRef(globs []string, ref string) bool {
	if len(globs) == 0 {
		return true
	}
	for _, glob := range globs {
		if stateport.MatchRefGlob(glob, ref) {
			return true
		}
	}
	return false
}

func holdWatchCall[T any](c apicontract.Caller, call apicontract.Call[T]) apicontract.Call[T] {
	if call == nil {
		return nil
	}
	return func(ctx context.Context) (T, error) { return call(holdCallerContext(ctx, c)) }
}
