package runlog

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// ArchiveReady is affirmative durable native ownership transfer, including
// replay after finalizer failure or after the native object has disappeared.
func (s *Store) ArchiveReady(ctx context.Context, id, uid string) (bool, error) {
	if err := checkID(id); err != nil {
		return false, err
	}
	if s.owner == nil {
		return false, storage(archiveUnknownReason, nil)
	}
	if err := s.lock(ctx); err != nil {
		return false, err
	}
	phase := archivePhase{epoch: s.epoch, idle: len(s.preparing) == 0}
	s.unlock()
	state, err := s.owner.ArchiveState(ctx, id)
	if err != nil {
		return false, err
	}
	if err := s.lock(ctx); err != nil {
		return false, err
	}
	defer s.unlock()
	if s.completionResolved(id, phase) {
		s.seal = nil
		s.epoch++
	}
	return state.Handoff != nil && state.Handoff.WorkflowUID == uid, nil
}

type archivePhase struct {
	epoch uint64
	idle  bool
}

func (s *Store) completionResolved(id string, phase archivePhase) bool {
	return phase.idle && phase.epoch == s.epoch && len(s.preparing) == 0 && s.seal != nil && s.seal.id == id && !s.seal.transfer
}

// CompleteArchive is called only after native sources have settled. Empty is
// affirmative native proof that there were no sources, never an absent Workflow.
func (s *Store) CompleteArchive(ctx context.Context, id, uid string, empty bool) error {
	if err := s.completeArchive(ctx, id, uid, empty); err != nil {
		return err
	}
	select {
	case s.retentionNeeded <- struct{}{}:
	default:
	}
	return nil
}

func (s *Store) completeArchive(ctx context.Context, id, uid string, empty bool) error {
	ready, err := s.ArchiveReady(ctx, id, uid)
	if err != nil || ready {
		return err
	}
	if err := s.completionGeneration(ctx, id); err != nil {
		return err
	}
	if err := s.startPreparation(ctx, id); err != nil {
		return err
	}
	defer func() { <-s.preparing }()
	state, err := s.owner.ArchiveState(ctx, id)
	if err != nil {
		return err // Retain the seal while SQL is unavailable.
	}
	if state.CompletionUnknown {
		s.retireSeal(ctx, id)
		return archiveUnavailable()
	}
	proof, err := s.completeFiles(ctx, id, empty, state.Generation)
	if err != nil {
		s.retireSeal(ctx, id)
		return err
	}
	proof.WorkflowUID = uid
	err = s.owner.CommitArchive(ctx, id, proof)
	resolve, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	confirmed, lookup := s.owner.ArchiveState(resolve, id)
	if lookup != nil {
		return errors.Join(err, lookup)
	}
	if confirmed.Handoff != nil && *confirmed.Handoff == proof {
		s.retireSeal(ctx, id)
		return nil
	}
	if confirmed.Receipt == "" {
		s.retireSeal(ctx, id)
	}
	return errors.Join(err, storage(archiveUnknownReason, nil))
}

func (s *Store) completionGeneration(ctx context.Context, id string) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	sealed := s.seal != nil && s.seal.id == id && !s.seal.transfer
	s.unlock()
	if sealed {
		return nil
	}
	if err := s.lockWrite(ctx, id); err != nil {
		return err
	}
	s.unlock()
	return nil
}

func (s *Store) startPreparation(ctx context.Context, id string) error {
	select {
	case s.preparing <- struct{}{}:
	default:
		return archiveSealed()
	}
	if err := s.sealArchive(ctx, id); err != nil {
		<-s.preparing
		return err
	}
	return nil
}

func (s *Store) completeFiles(ctx context.Context, id string, empty bool, generation int64) (proof logcontract.ArchiveProof, err error) {
	if err := s.lock(ctx); err != nil {
		return proof, err
	}
	defer s.unlock()
	saved, err := s.load(id)
	if err != nil {
		return proof, err
	}
	if saved.CompletionUnknown {
		return proof, archiveUnavailable()
	}
	if err := s.requireArchiveIndex(id, empty); err != nil {
		return proof, err
	}
	if slices.ContainsFunc(saved.Containers, func(c ContainerLog) bool { return c.State != Captured }) {
		return proof, archiveSealed()
	}
	if err := s.reconcileDelivery(id, &saved); err != nil {
		return proof, err
	}
	saved.Generation = generation
	if err := s.archiveStep("handoff.before-body-sync"); err != nil {
		return proof, err
	}
	if err := s.syncBody(id, saved.Size); err != nil {
		return proof, err
	}
	if err := s.archiveStep("handoff.after-body-sync"); err != nil {
		return proof, err
	}
	if err := s.save(id, saved); err != nil {
		return proof, err
	}
	s.infrastructureHealth.purge(id)
	delete(s.deliveries, id)
	snapshot, err := s.archiveSnapshot(id)
	return snapshot.Proof, err
}

func (s *Store) requireArchiveIndex(id string, empty bool) error {
	_, err := s.root.Lstat(id + ".index.json")
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) || !empty {
		return storage(archiveUnknownReason, err)
	}
	// Initial absence is affirmative only when neither owned name existed.
	// Even a zero-byte body can have required infrastructure in its lost index.
	if _, err := s.root.Lstat(id + ".log"); !errors.Is(err, os.ErrNotExist) {
		return archiveUnavailable()
	}
	return nil
}

func (s *Store) syncBody(id string, size int64) error {
	body, err := s.openBody(id, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) && size == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	info, err := body.Stat()
	if err != nil || info.Size() != size {
		return storage(retainedLogBytesAreUnavailableReason, err)
	}
	return body.Sync()
}

func archiveUnavailable() error {
	return publicerr.New(publicerr.Conflict, archiveUnknownReason, archiveUnknownRemedy, nil)
}
