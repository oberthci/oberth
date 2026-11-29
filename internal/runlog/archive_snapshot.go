package runlog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/oberthci/oberth/internal/logcontract"
)

// archiveSnapshot runs outside the gate on a sealed, synced generation. Its full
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
			s.retireSeal(ctx, id) // No transfer has been attempted by this preparation.
			<-s.preparing
		}
	}()
	state, err := s.owner.ArchiveState(ctx, id)
	if err != nil {
		return nil, err
	}
	if state.Handoff == nil || state.Receipt != "" {
		return nil, archiveUnavailable()
	}
	// The target seal keeps this generation stable while unrelated archives
	// continue through the root gate during bounded snapshot decoding.
	if err := s.archiveStep("prepare.before-snapshot"); err != nil {
		return nil, err
	}
	snapshot, err := s.archiveSnapshot(id)
	snapshot.Proof.WorkflowUID = state.Handoff.WorkflowUID
	if err != nil || snapshot.Proof != *state.Handoff {
		return nil, errors.Join(err, archiveUnavailable())
	}
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.unlock()
	p := &ArchivePreparation{store: s, id: id, Snapshot: snapshot, held: true}
	s.seal.preparation = p
	retained = true
	return p, nil
}
