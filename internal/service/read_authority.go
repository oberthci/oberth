package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/actor"
)

type readAuthority struct {
	actor  actor.Actor
	action string
}

// One page uses one current actor snapshot, then confirms it before delivery.
// A scope or role change discards the whole result, including earlier rows.
func authorizedRead[T any](ctx context.Context, s *Service, authority readAuthority, read func(context.Context, actor.Actor) (T, error)) (T, error) {
	var zero T
	a, err := s.allow(ctx, authority.actor, authority.action)
	if err != nil {
		return zero, err
	}
	value, err := read(withNextRead(ctx, authority.action), a)
	if err != nil {
		return zero, err
	}
	current, err := s.allow(ctx, a, authority.action)
	if err != nil {
		return zero, err
	}
	if !sameReadAuthority(current, a) {
		return zero, refuse(forbidden)
	}
	return value, nil
}

// Identity and action are checked by allow; a prepared result also requires the
// same disclosure role and repository scope when it is delivered.
func sameReadAuthority(a, b actor.Actor) bool {
	return a.Admin == b.Admin && slices.Equal(a.Scope, b.Scope)
}
