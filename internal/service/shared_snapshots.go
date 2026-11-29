package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) sharedEvents(ctx context.Context, a actor.Actor, f stateport.EventFilter, q eventQuery) (model.EventPage, error) {
	// Expanded catalogue scope is not a list of explicitly selected repositories.
	selectors := append(slices.Clone(q.Repos), q.runRepositories...)
	key, err := readKey(a, struct {
		Filter       stateport.EventFilter
		Repositories []string
	}{f, selectors})
	if err != nil {
		return model.EventPage{}, err
	}
	return sharedRead(ctx, s, &s.eventReads, sharedQuery[model.EventPage]{
		key: key, scope: eventChangeScope(a, q),
		read: func(ctx context.Context) (model.EventPage, error) { return s.c.Events.Events(ctx, f) },
		recheck: func(ctx context.Context) error {
			return s.recheckSnapshot(ctx, readAuthority{a, "events_wait"}, selectors...)
		},
		clone:    model.EventPage.Clone,
		complete: func(p model.EventPage) bool { return len(p.Events) > 0 || p.Gap || p.HasMore },
	})
}

func (s *Service) sharedRunState(ctx context.Context, authority readAuthority, r stateport.Run) (stateport.RunState, error) {
	key, err := readKey(authority.actor, r.ID)
	if err != nil {
		return stateport.RunState{}, err
	}
	return sharedRead(ctx, s, &s.runReads, sharedQuery[stateport.RunState]{
		key:      key,
		scope:    stateport.ChangeScope{Runs: []string{r.ID}, Invalidations: []string{r.Repo}},
		read:     func(ctx context.Context) (stateport.RunState, error) { return s.c.Runs.RunState(ctx, r.ID) },
		recheck:  func(ctx context.Context) error { return s.recheckSnapshot(ctx, authority, r.Repo) },
		clone:    func(v stateport.RunState) stateport.RunState { v.RunSummary = v.Clone(); return v },
		complete: func(stateport.RunState) bool { return false },
	})
}

func (s *Service) recheckSnapshot(ctx context.Context, authority readAuthority, repositories ...string) error {
	current, err := s.allow(ctx, authority.actor, authority.action)
	if err != nil {
		return err
	}
	if !slices.Equal(current.Scope, authority.actor.Scope) {
		return refuse(forbidden)
	}
	for _, repo := range repositories {
		if _, err := s.resolveRepo(ctx, current, repo); err != nil {
			return err
		}
	}
	return nil
}

type promotionSnapshot struct {
	result  apicontract.PromotionWaitResult
	settled bool
}

func (v promotionSnapshot) clone() promotionSnapshot {
	if v.result.Promotion != nil {
		p := v.result.Promotion.Clone()
		v.result.Promotion = &p
	}
	if v.result.Publication != nil {
		p := v.result.Publication.Clone()
		v.result.Publication = &p
	}
	return v
}

func (s *Service) sharedPromotion(ctx context.Context, a actor.Actor, p model.Promotion) (apicontract.PromotionWaitResult, bool, error) {
	key, err := readKey(a, p.ID)
	if err != nil {
		return apicontract.PromotionWaitResult{}, false, err
	}
	value, err := sharedRead(ctx, s, &s.promotionReads, sharedQuery[promotionSnapshot]{
		key: key, scope: stateport.ChangeScope{Repositories: []string{p.Repo}},
		read: func(ctx context.Context) (promotionSnapshot, error) {
			result, settled, err := s.promotionOutcome(ctx, p.ID)
			return promotionSnapshot{result, settled}, err
		},
		recheck: func(ctx context.Context) error {
			return s.recheckSnapshot(ctx, readAuthority{a, "promote_status"}, p.Repo)
		},
		clone: promotionSnapshot.clone, complete: func(promotionSnapshot) bool { return false },
	})
	return value.result, value.settled, err
}
