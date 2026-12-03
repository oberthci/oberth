package runlog

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// BindRetention budgets eligible log bodies, oldest finished first. Protected
// archives and permanent indexes remain outside this budget.
func (s *Store) BindRetention(bytes int64, candidates func(context.Context) ([]string, error)) {
	s.retentionBytes, s.retentionCandidates = bytes, candidates
}

// RetentionNeeded coalesces successful handoffs for the existing maintenance loop.
func (s *Store) RetentionNeeded() <-chan struct{} { return s.retentionNeeded }

// EnforceRetention runs single-flight in the existing maintenance loop. Failed
// candidates remain intact; other finished bodies can still release the budget.
func (s *Store) EnforceRetention(ctx context.Context) error {
	if s.retentionBytes == 0 || s.retentionCandidates == nil || !s.retentionRunning.CompareAndSwap(false, true) {
		return nil
	}
	defer s.retentionRunning.Store(false)
	var pending []string
	usage, err := s.inventoryProtection(ctx, func() time.Time { return time.Time{} }, nil, &pending)
	if err != nil {
		return err
	}
	retained := usage.Body.Logical
	var ids []string
	if retained > s.retentionBytes {
		retained, ids, err = s.retentionPressure(ctx)
		if err != nil {
			return err
		}
	}
	return s.enforceRetainedBodies(ctx, retained, append(pending, ids...), len(pending))
}

// Only candidate bodies can release this budget. Invalid files are refused by
// trimBody individually so they cannot block accounting for later candidates.
func (s *Store) retentionPressure(ctx context.Context) (int64, []string, error) {
	ids, err := s.retentionCandidates(ctx)
	if err != nil {
		return 0, nil, err
	}
	var retained int64
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return 0, nil, err
		}
		body, err := s.archiveFile(id + ".log")
		if err != nil {
			continue
		}
		retained += body.Logical
	}
	return retained, ids, nil
}

func (s *Store) enforceRetainedBodies(ctx context.Context, retained int64, ids []string, pending int) error {
	var failures error
	seen := make(map[string]bool)
	for at, id := range ids {
		if at >= pending && retained <= s.retentionBytes {
			break
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		removed, recheck, err := s.trimBody(ctx, id)
		var busy archiveSealError
		if err != nil {
			s.trimRefusals.Add(1)
			if !errors.As(err, &busy) {
				failures = errors.Join(failures, err)
			}
		}
		retained -= removed
		if !recheck {
			continue
		}
		if retained <= s.retentionBytes {
			continue
		}
		// A refused candidate may have gained protection after the snapshot.
		// Refresh pressure before deciding whether another body must be lost.
		var refreshErr error
		retained, _, refreshErr = s.retentionPressure(ctx)
		if refreshErr != nil {
			return errors.Join(failures, refreshErr)
		}
	}
	return failures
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
func (s *Store) trimBody(ctx context.Context, id string) (removed int64, recheck bool, err error) {
	if err := checkID(id); err != nil {
		return 0, false, err
	}
	body, err := s.archiveFile(id + ".log")
	if err != nil || !body.Present || body.Logical == 0 {
		return 0, false, err
	}
	if err := s.startPreparation(ctx, id); err != nil {
		return 0, false, err
	}
	defer func() { s.retireSeal(ctx, id); <-s.preparing }()
	proof, err := s.owner.BeginArchiveTrim(ctx, id)
	if err != nil || proof == nil {
		return 0, true, err
	}
	if err := s.lock(ctx); err != nil {
		return 0, false, err
	}
	defer s.unlock()
	removed, err = s.trimSealedBody(id, *proof)
	return removed, false, err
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
