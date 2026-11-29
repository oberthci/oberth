package runlog

import (
	"bytes"
	"context"
	"sync"

	"github.com/oberthci/oberth/internal/logcontract"
)

// ArchivePreparation owns one bounded snapshot. An unresolved outcome remains
// reachable through the target seal after its caller returns. It never deletes.
type ArchivePreparation struct {
	store     *Store
	id        string
	Snapshot  logcontract.ArchiveSnapshot
	mu        sync.Mutex
	held      bool
	resolved  bool
	confirmed bool
}

// ReconcileArchive joins only a suspended same-target transfer. An in-flight
// begin cannot be mistaken for confirmed absence by another operator request.
func (s *Store) ReconcileArchive(ctx context.Context, id string) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	var p *ArchivePreparation
	if s.seal != nil && s.seal.id == id {
		p = s.seal.preparation
	}
	s.unlock()
	if p == nil {
		return nil
	}
	_, err := p.resolve(ctx, false)
	return err
}

// Resolve always releases the shared slot. Unknown or mismatched SQL outcomes
// keep the target sealed and its snapshot available to ReconcileArchive.
func (p *ArchivePreparation) Resolve(ctx context.Context) (bool, error) {
	return p.resolve(ctx, true)
}

func (p *ArchivePreparation) resolve(ctx context.Context, caller bool) (bool, error) {
	p.mu.Lock() // The owning resolver must join cleanup even during contention.
	defer p.mu.Unlock()
	if p.resolved {
		return p.confirmed, nil
	}
	if p.held && !caller {
		return false, archiveSealed()
	}
	if !p.held {
		select {
		case p.store.preparing <- struct{}{}:
			p.held = true
		default:
			return false, archiveSealed()
		}
	}
	defer func() { p.held = false; <-p.store.preparing }()
	state, err := p.store.owner.ArchiveState(ctx, p.id)
	if err != nil {
		return false, err
	}
	if state.Receipt != "" && !p.matches(state.Snapshot) {
		return false, archiveUnavailable()
	}
	p.store.retireSeal(ctx, p.id)
	p.resolved, p.confirmed = true, state.Receipt != ""
	return p.confirmed, nil
}

func (p *ArchivePreparation) matches(snapshot *logcontract.ArchiveSnapshot) bool {
	return snapshot != nil && snapshot.Proof == p.Snapshot.Proof && bytes.Equal(snapshot.Infrastructure, p.Snapshot.Infrastructure)
}
