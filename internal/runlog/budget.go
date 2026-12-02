package runlog

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// BindRetention configures the one budget before log users start. Candidates
// come from the durable run owner, oldest finished first; indexes never expire.
func (s *Store) BindRetention(bytes int64, candidates func(context.Context) ([]string, error)) {
	s.retentionBytes, s.retentionCandidates = bytes, candidates
}

// EnforceRetention reuses the archive seal, never queues work or removes an
// active capture. Protected bytes may exceed the budget; status reports excess.
func (s *Store) EnforceRetention(ctx context.Context) error {
	if s.retentionBytes == 0 || s.retentionCandidates == nil {
		return nil
	}
	usage, err := s.Inventory(ctx, func() time.Time { return time.Time{} })
	if err != nil {
		return err
	}
	retained := usage.Body.Logical + usage.Index.Logical
	if retained <= s.retentionBytes && usage.PendingTrims == 0 {
		return nil
	}
	ids, err := s.retentionCandidates(ctx)
	if err != nil {
		return err
	}
	return s.enforceRetainedBodies(ctx, retained, ids)
}

func (s *Store) enforceRetainedBodies(ctx context.Context, retained int64, ids []string) error {
	for _, id := range ids {
		trimmed, err := s.trimmed(id)
		if err != nil {
			return err
		}
		if !trimmed && retained <= s.retentionBytes {
			continue
		}
		removed, err := s.trimBody(ctx, id)
		var busy archiveSealError
		if errors.As(err, &busy) {
			continue
		}
		if err != nil {
			return err
		}
		retained -= removed
	}
	return nil
}

func (s *Store) trimmed(id string) (bool, error) {
	info, err := s.root.Lstat(id + ".trimmed")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		return false, storage(cannotInspectLogTrimMarkerReason, err)
	}
	return true, nil
}

// A durable zero-byte marker precedes unlink. The original index and handoff
// stay byte-for-byte intact, including spans and delivery evidence. Replay
// finishes an interrupted unlink, and the marker fences any later writer.
func (s *Store) trimBody(ctx context.Context, id string) (int64, error) {
	if err := checkID(id); err != nil {
		return 0, err
	}
	body, err := s.archiveFile(id + ".log")
	if err != nil || !body.Present || body.Logical == 0 {
		return 0, err
	}
	if err := s.startPreparation(ctx, id); err != nil {
		return 0, err
	}
	defer func() { s.retireSeal(ctx, id); <-s.preparing }()
	state, err := s.owner.ArchiveState(ctx, id)
	if err != nil {
		return 0, err
	}
	if state.Handoff == nil || state.Receipt != "" || state.CompletionUnknown {
		return 0, nil
	}
	if err := s.lock(ctx); err != nil {
		return 0, err
	}
	defer s.unlock()
	return s.trimSealedBody(id, *state.Handoff)
}

func (s *Store) trimSealedBody(id string, proof logcontract.ArchiveProof) (int64, error) {
	for _, file := range removalFiles(id, proof) {
		if _, err := s.validateRemovalFile(id, file); err != nil {
			return 0, err
		}
	}
	body, err := s.archiveFile(id + ".log")
	if err != nil || !body.Present || body.Logical == 0 {
		return 0, err
	}
	if err := s.recordTrim(id); err != nil {
		return 0, err
	}
	if err := s.archiveStep("trim.before-unlink"); err != nil {
		return 0, err
	}
	if err := s.root.Remove(id + ".log"); err != nil {
		return 0, storage(cannotTrimRetainedLogReason, err)
	}
	if err := s.syncDirectory(); err != nil {
		return 0, err
	}
	return body.Logical, nil
}

func trimmedError() error {
	return publicerr.New(publicerr.Conflict, trimmedReason, purgedRemedy, nil)
}

func (s *Store) recordTrim(id string) error {
	marker, err := s.root.OpenFile(id+".trimmed", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = errors.Join(marker.Sync(), marker.Close())
	} else if errors.Is(err, os.ErrExist) {
		_, err = s.trimmed(id)
	}
	if err != nil {
		return storage(cannotRecordLogTrimReason, err)
	}
	return s.syncDirectory()
}
