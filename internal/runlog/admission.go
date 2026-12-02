package runlog

import (
	"context"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

const maxArchiveAdmissions = 1024

type archiveSealError struct{}

func (archiveSealError) Error() string { return archiveSealedReason }
func archiveSealed() error {
	return publicerr.New(publicerr.Conflict, archiveSealedReason, archiveSealedRemedy, archiveSealError{})
}

// BindArchiveOwner runs once, before recovery, delivery or any log user starts.
func (s *Store) BindArchiveOwner(owner logcontract.ArchiveOwner) { s.owner = owner }

// lockWrite returns with the root gate held. Database admission always happens
// outside it. Same-target cache misses join; seals refuse an opening target.
func (s *Store) lockWrite(ctx context.Context, id string) error {
	for {
		if err := s.lock(ctx); err != nil {
			return err
		}
		if err := s.writeFence(id); err != nil {
			s.unlock()
			return err
		}
		if s.writeAdmitted(id) {
			return nil
		}
		if ready, ok := s.opening[id]; ok {
			s.unlock()
			select {
			case <-ready:
				continue
			case <-ctx.Done():
				return storage(logOperationCanceledReason, ctx.Err())
			}
		}
		if len(s.opening) >= maxArchiveAdmissions {
			s.unlock()
			return archiveSealed()
		}
		s.opening[id] = make(chan struct{})
		s.unlock()
		if err := s.openGeneration(ctx, id); err != nil {
			return err
		}
	}
}

func (s *Store) openGeneration(ctx context.Context, id string) error {
	generation, err := s.owner.ReopenArchive(ctx, id)
	// Cleanup must complete even when the SQL deadline expired. No SQL or
	// network work holds the gate, so this only joins bounded local operations.
	_ = s.lock(context.WithoutCancel(ctx))
	defer s.unlock()
	close(s.opening[id])
	delete(s.opening, id)
	if err != nil {
		return err
	}
	if len(s.admitted) >= maxArchiveAdmissions {
		for old := range s.admitted {
			delete(s.admitted, old)
			break
		}
	}
	s.admitted[id] = generation
	return nil
}

type archiveSeal struct {
	id          string
	transfer    bool
	preparation *ArchivePreparation
}

func (s *Store) sealArchive(ctx context.Context, id string) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.unlock()
	if s.seal != nil {
		if s.seal.id == id {
			if s.seal.preparation != nil {
				return archiveSealed()
			}
			s.epoch++ // A fresh attempt invalidates reads from before this phase.
			return nil
		}
		return archiveSealed()
	}
	if s.archiveBusy(id) {
		return archiveSealed()
	}
	s.seal = &archiveSeal{id: id}
	s.epoch++
	delete(s.admitted, id)
	return nil
}

func (s *Store) archiveBusy(id string) bool {
	if _, ok := s.opening[id]; ok {
		return true
	}
	if f := s.deliveries[id]; f != nil && f.active > 0 {
		return true
	}
	busy := false
	s.active.Range(func(k, _ any) bool { busy = busy || k.(captureKey).run == id; return !busy })
	s.following.Range(func(k, _ any) bool { busy = busy || k.(streamKey).run == id; return !busy })
	return busy
}

func (s *Store) retireSeal(ctx context.Context, id string) {
	_ = s.lock(context.WithoutCancel(ctx))
	defer s.unlock()
	if s.seal != nil && s.seal.id == id {
		s.seal = nil
		s.epoch++
	}
}

func (s *Store) writeAdmitted(id string) bool {
	_, ok := s.admitted[id]
	return ok || s.owner == nil
}

func (s *Store) writeFence(id string) error {
	trimmed, err := s.trimmed(id)
	if err != nil {
		return err
	}
	if trimmed {
		return trimmedError()
	}
	if s.seal != nil && s.seal.id == id {
		return archiveSealed()
	}
	return nil
}
