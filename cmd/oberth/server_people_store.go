package main

import (
	"context"
	"errors"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

// Authority changes settle accepted receives before returning their receipt.
type serverPeopleStore struct {
	*store.Store
	owner *serverOwners
}

func (s serverPeopleStore) RevokeKey(ctx context.Context, a stateport.Action, fingerprint string) error {
	return s.settleReceives(ctx, s.Store.RevokeKey(ctx, a, fingerprint))
}
func (s serverPeopleStore) ReplaceKey(ctx context.Context, a stateport.Action, r stateport.KeyReplacement) error {
	return s.settleReceives(ctx, s.Store.ReplaceKey(ctx, a, r))
}
func (s serverPeopleStore) ArchiveRepository(ctx context.Context, a stateport.Action, id int64) error {
	return s.settleReceives(ctx, s.Store.ArchiveRepository(ctx, a, id))
}
func (s serverPeopleStore) RemoveRepository(ctx context.Context, a stateport.Action, id int64) error {
	err := s.owner.cache.RegistrationChange(ctx, "", func() error {
		if err := s.Store.RemoveRepository(ctx, a, id); err != nil {
			return err
		}
		return (serverAdministration{s.owner}).removeRepositoryKey(id)
	})
	return s.settleReceives(ctx, err)
}
func (s serverPeopleStore) settleReceives(ctx context.Context, err error) error {
	if err == nil {
		s.owner.notice(s.owner.abandonUnauthorizedReceives(ctx))
	}
	return err
}

func (o *serverOwners) abandonUnauthorizedReceives(ctx context.Context) error {
	records, err := o.cache.PendingReceives(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, record := range records {
		if record.State != "ready" {
			continue
		}
		err := o.receiveDeliveryAuthority(ctx, record.Event)
		var abandoned *gitcache.AbandonReceiveError
		if errors.As(err, &abandoned) {
			err = o.cache.AbandonReceive(ctx, record.Event.Repository, record.Event.ID)
		}
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (o *serverOwners) maintainReceives(ctx context.Context) error {
	return errors.Join(o.cache.ReplayPending(ctx, o.deliver), o.cache.GC(ctx))
}

// Registration writes share the cache evidence fence; probes and schedule
// reconciliation run outside it.
func (s serverPeopleStore) RegisterRepository(ctx context.Context, a stateport.Action, name string) (stateport.Repository, error) {
	var r stateport.Repository
	err := s.owner.cache.RegistrationChange(ctx, name, func() (err error) {
		r, err = s.Store.RegisterRepository(ctx, a, name)
		return err
	})
	return r, err
}

func (s serverPeopleStore) RegisterUpstreamBinding(ctx context.Context, a stateport.Action, u stateport.Upstream) error {
	return s.owner.cache.RegistrationChange(ctx, u.Name, func() error {
		return s.Store.RegisterUpstreamBinding(ctx, a, u)
	})
}

func (s serverPeopleStore) RemoveUpstream(ctx context.Context, a stateport.Action, name string) error {
	return s.owner.cache.RegistrationChange(ctx, name, func() error {
		return s.Store.RemoveUpstream(ctx, a, name)
	})
}
