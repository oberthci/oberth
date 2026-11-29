package runlog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"

	"github.com/oberthci/oberth/internal/logcontract"
)

// archiveSnapshot runs under the gate on a sealed, synced generation. Its full
// persisted set includes successful deliveries; Infrastructure intentionally does not.
func (s *Store) archiveSnapshot(id string) (logcontract.ArchiveSnapshot, error) {
	var out logcontract.ArchiveSnapshot
	saved, data, err := s.archiveSnapshotIndex(id)
	if err != nil {
		return out, err
	}
	entries := saved.Infrastructure
	if entries == nil {
		entries = []InfrastructureReceipt{}
	}
	out.Infrastructure, err = json.Marshal(entries)
	if err != nil || len(out.Infrastructure) > logcontract.MaxInfrastructureBytes {
		return out, storage(archiveBoundReason, err)
	}
	p := &out.Proof
	p.Version, p.Generation, p.Digest = logcontract.ArchiveVersion, saved.Generation, fmt.Sprintf("%x", sha256.Sum256(data))
	if p.Body, err = s.archiveFile(id + ".log"); err != nil {
		return out, err
	}
	if p.Index, err = s.archiveFile(id + ".index.json"); err != nil {
		return out, err
	}
	if !p.Index.Present || p.Body.Logical != saved.Size {
		return out, archiveUnavailable()
	}
	p.Empty = !p.Body.Present && len(saved.Containers) == 0
	return out, nil
}

func (s *Store) archiveSnapshotIndex(id string) (index, []byte, error) {
	data, err := s.indexBytes(id)
	if err != nil {
		return index{}, nil, err
	}
	saved, err := decodeIndex(data, id)
	if err != nil {
		return saved, nil, err
	}
	if saved.CompletionUnknown || saved.Generation == 0 {
		return saved, nil, archiveUnavailable()
	}
	if saved.PendingDeliveries != 0 || len(saved.Infrastructure) > logcontract.MaxInfrastructureRecords {
		return saved, nil, storage(archiveBoundReason, nil)
	}
	return saved, data, nil
}

func (s *Store) archiveFile(name string) (logcontract.ArchiveFile, error) {
	var out logcontract.ArchiveFile
	info, err := s.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return out, storage(logEvidenceMustBeARegularFileReason, err)
	}
	allocation, ok := logcontract.FileStorage(info)
	stat, physical := info.Sys().(*syscall.Stat_t)
	if !ok || !physical {
		return out, archiveUnavailable()
	}
	out.Present, out.Device, out.Inode = true, uint64(stat.Dev), stat.Ino
	out.Logical, out.Allocated = allocation.Logical, allocation.Allocated
	return out, nil
}

// ArchivePreparation holds the single transfer slot and target seal until SQL
// has definitively resolved ownership. No deletion is performed by this phase.
type ArchivePreparation struct {
	store    *Store
	id       string
	Snapshot logcontract.ArchiveSnapshot
	once     sync.Once
}

func (s *Store) PrepareArchive(ctx context.Context, id string) (*ArchivePreparation, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	if s.owner == nil {
		return nil, archiveUnavailable()
	}
	if err := s.startPreparation(ctx, id); err != nil {
		return nil, err
	}
	_ = s.lock(context.WithoutCancel(ctx))
	s.seal.transfer = true
	s.unlock()
	retained := false
	defer func() {
		if !retained {
			<-s.preparing
		}
	}()
	state, err := s.owner.ArchiveState(ctx, id)
	if err != nil {
		return nil, err
	}
	if state.Handoff == nil || state.Receipt != "" {
		s.retireSeal(ctx, id)
		return nil, archiveUnavailable()
	}
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	snapshot, err := s.archiveSnapshot(id)
	s.unlock()
	snapshot.Proof.WorkflowUID = state.Handoff.WorkflowUID
	if err != nil || snapshot.Proof != *state.Handoff {
		s.retireSeal(ctx, id)
		return nil, errors.Join(err, archiveUnavailable())
	}
	retained = true
	return &ArchivePreparation{store: s, id: id, Snapshot: snapshot}, nil
}

// Resolve retires a transient seal only after a confirmed SQL lookup. An
// unavailable database retains the seal; no cancellation is interpreted as absence.
func (p *ArchivePreparation) Resolve(ctx context.Context) (bool, error) {
	state, err := p.store.owner.ArchiveState(ctx, p.id)
	if err != nil {
		return false, err
	}
	if state.Receipt == "" {
		p.release(ctx)
		return false, nil
	}
	if state.Snapshot == nil || state.Snapshot.Proof != p.Snapshot.Proof || !bytes.Equal(state.Snapshot.Infrastructure, p.Snapshot.Infrastructure) {
		return false, archiveUnavailable()
	}
	p.release(ctx)
	return true, nil
}

func (p *ArchivePreparation) release(ctx context.Context) {
	p.once.Do(func() { p.store.retireSeal(ctx, p.id); <-p.store.preparing })
}
