package runlog

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/oberthci/oberth/internal/logcontract"
)

func ownedRun(name string) string {
	for _, suffix := range []string{".index.json", ".log"} {
		if strings.HasSuffix(name, suffix) {
			id := strings.TrimSuffix(name, suffix)
			if validID(id) {
				return id
			}
		}
	}
	return ""
}

type archiveRemovalOps struct {
	remove func(string) error
	sync   func() error
}

// Purge uses only the confirmed, versioned transfer as removal authority. SQL
// lookup is outside the gate; each bounded filesystem step takes it separately.
// Removed bytes describe this attempt, never physical reclamation credit.
func (s *Store) Purge(ctx context.Context, id string) (logcontract.ArchiveRemoval, error) {
	var out logcontract.ArchiveRemoval
	if err := checkID(id); err != nil {
		return out, err
	}
	if s.owner == nil {
		return out, archiveUnavailable()
	}
	state, err := s.owner.ArchiveState(ctx, id)
	if err != nil {
		return out, err
	}
	if state.Receipt == "" || state.Snapshot == nil {
		return out, archiveUnavailable()
	}
	if state.Completed {
		return out, nil
	}
	if !state.Snapshot.Proof.PurgeMetadataFits(id, state.Receipt) {
		return out, storage(archiveBoundReason, nil)
	}
	if err := s.startPreparation(ctx, id); err != nil {
		return out, err
	}
	defer func() { s.retireSeal(ctx, id); <-s.preparing }()
	_ = s.lock(context.WithoutCancel(ctx))
	s.seal.transfer = true
	s.unlock()
	return s.removeArchive(ctx, id, state.Snapshot.Proof, archiveRemovalOps{s.root.Remove, s.syncDirectory})
}

func (s *Store) removeArchive(ctx context.Context, id string, proof logcontract.ArchiveProof, ops archiveRemovalOps) (out logcontract.ArchiveRemoval, resultErr error) {
	out.BodyRemaining, out.IndexRemaining = proof.Body.Present, proof.Index.Present
	defer func() {
		s.sampleRemoval(context.WithoutCancel(ctx), id, &out)
		if resultErr != nil {
			out.Reason = logPurgeStoppedReason
		}
	}()
	// Check both surviving identities before changing either name. Replay may
	// observe either name absent, including after an unsynced unlink reappeared.
	if err := s.validateRemoval(ctx, id, proof); err != nil {
		return out, err
	}
	for i, file := range removalFiles(id, proof) {
		removed, err := s.removeArchiveName(ctx, id, file, ops.remove)
		if err != nil {
			return out, err
		}
		out.RemovedLogical += removed
		if i == 0 {
			out.BodyRemaining = false
		} else {
			out.IndexRemaining = false
		}
	}
	if err := s.lock(ctx); err != nil {
		return out, err
	}
	defer s.unlock()
	if !s.removalSealed(id) {
		return out, archiveSealed()
	}
	// Even an all-missing replay must cross the directory durability boundary.
	if err := ops.sync(); err != nil {
		return out, err
	}
	out.DirectorySynced = true
	s.infrastructureHealth.purge(id)
	return out, nil
}

func (s *Store) removalSealed(id string) bool {
	return s.seal != nil && s.seal.id == id && s.seal.transfer && !s.archiveBusy(id)
}

func (s *Store) validateRemoval(ctx context.Context, id string, proof logcontract.ArchiveProof) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.unlock()
	if !s.removalSealed(id) || proof.Version != logcontract.ArchiveVersion || proof.Generation <= 0 || !proof.Index.Present {
		return archiveUnavailable()
	}
	for _, file := range removalFiles(id, proof) {
		if _, err := s.validateRemovalFile(id, file); err != nil {
			return err
		}
	}
	return nil
}

type archiveRemovalFile struct {
	name     string
	expected logcontract.ArchiveFile
	digest   string
}

func removalFiles(id string, proof logcontract.ArchiveProof) [2]archiveRemovalFile {
	return [2]archiveRemovalFile{{name: id + ".log", expected: proof.Body}, {name: id + ".index.json", expected: proof.Index, digest: proof.Digest}}
}

// validateRemovalFile runs under the root gate before changing either name and
// again at its unlink. Missing names are allowed only after durable transfer.
func (s *Store) validateRemovalFile(id string, file archiveRemovalFile) (logcontract.ArchiveFile, error) {
	actual, err := s.archiveFile(file.name)
	if err != nil || actual.Present && actual != file.expected {
		return actual, errors.Join(err, archiveUnavailable())
	}
	if actual.Present && file.digest != "" {
		data, err := s.indexBytes(id)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != file.digest {
			return actual, errors.Join(err, archiveUnavailable())
		}
	}
	return actual, nil
}

func (s *Store) removeArchiveName(ctx context.Context, id string, file archiveRemovalFile, remove func(string) error) (int64, error) {
	if err := s.lock(ctx); err != nil {
		return 0, err
	}
	defer s.unlock()
	if !s.removalSealed(id) {
		return 0, archiveSealed()
	}
	actual, err := s.validateRemovalFile(id, file)
	if err != nil || !actual.Present {
		return 0, err
	}
	if err := remove(file.name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, storage(logPurgeStoppedReason, err)
	}
	return actual.Logical, nil
}

func (s *Store) sampleRemoval(ctx context.Context, id string, out *logcontract.ArchiveRemoval) {
	_ = s.lock(ctx)
	defer s.unlock()
	out.RemainingKnown = true
	for i, name := range []string{id + ".log", id + ".index.json"} {
		_, err := s.root.Lstat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			out.RemainingKnown = false
		}
		remaining := !errors.Is(err, os.ErrNotExist)
		if i == 0 {
			out.BodyRemaining = remaining
		} else {
			out.IndexRemaining = remaining
		}
	}
}
