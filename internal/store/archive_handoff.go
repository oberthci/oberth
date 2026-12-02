package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// ReopenArchive invalidates the handoff before a process admits a writer.
// A purge row, including a legacy or completed row, always fences reopening.
func (s *Store) ReopenArchive(ctx context.Context, id string) (int64, error) {
	var generation int64
	err := s.observe(ctx, func(tx *sql.Tx) error {
		if err := archiveAvailable(ctx, tx, id, true); err != nil {
			return err
		}
		return databaseError(tx.QueryRowContext(ctx, `UPDATE runs SET archive_generation=archive_generation+1,archive_handoff='' WHERE id=? RETURNING archive_generation`, id).Scan(&generation))
	})
	return generation, err
}

// CommitArchive retains only the identity; the complete infrastructure snapshot
// remains owned by the synced index until BeginArchivePurge commits.
func (s *Store) CommitArchive(ctx context.Context, id string, proof logcontract.ArchiveProof) error {
	if !validArchiveProof(proof) {
		return refuse(invalid, nil)
	}
	return s.purgeOperation("handoff", func() error {
		return s.observe(ctx, func(tx *sql.Tx) error { return s.commitArchiveHandoff(ctx, tx, id, proof) })
	})
}

func (s *Store) ArchiveState(ctx context.Context, id string) (logcontract.ArchiveState, error) {
	var out logcontract.ArchiveState
	var handoff, snapshot, begun, completed string
	var version int
	err := s.readers.QueryRowContext(ctx, `SELECT r.archive_generation,r.archive_handoff,coalesce(p.receipt,''),coalesce(p.completed,0),coalesce(p.snapshot,''),coalesce(p.begun_at,''),coalesce(p.completed_at,''),coalesce(p.version,0),r.archive_unknown FROM runs r LEFT JOIN purge p ON p.run_id=r.id WHERE r.id=?`, id).Scan(&out.Generation, &handoff, &out.Receipt, &out.Completed, &snapshot, &begun, &completed, &version, &out.CompletionUnknown)
	if err != nil {
		return out, databaseError(err)
	}
	if handoff != "" {
		if err := json.Unmarshal([]byte(handoff), &out.Handoff); err != nil {
			return out, refuse(invalid, err)
		}
		if out.Handoff == nil || !validArchiveProof(*out.Handoff) {
			return out, refuse(invalid, nil)
		}
	}
	if snapshot != "" {
		var record archivePurgeRecord
		if err := json.Unmarshal([]byte(snapshot), &record); err != nil {
			return out, refuse(invalid, err)
		}
		if version != logcontract.ArchiveVersion || !validArchiveSnapshot(record.ArchiveSnapshot) {
			return out, refuse(invalid, nil)
		}
		out.Snapshot, out.Removal = &record.ArchiveSnapshot, record.Removal
	}
	out.BegunAt, _ = time.Parse(time.RFC3339Nano, begun)
	out.CompletedAt, _ = time.Parse(time.RFC3339Nano, completed)
	return out, nil
}

// MarkArchiveUnknown retains failed callback registration independently of the
// log volume. Later writes and process restarts cannot turn it into completion.
func (s *Store) MarkArchiveUnknown(ctx context.Context, id string) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		r, err := loadRun(ctx, tx, id)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE runs SET archive_unknown=1,archive_handoff='' WHERE id=?`, id)
		if err == nil {
			s.noteChange(stateport.Change{Repository: r.Repo, Run: id})
		}
		return databaseError(err)
	})
}

func (s *Store) commitArchiveHandoff(ctx context.Context, tx *sql.Tx, id string, proof logcontract.ArchiveProof) error {
	if err := s.purgeStep("handoff.after-acquire"); err != nil {
		return err
	}
	r, err := loadRun(ctx, tx, id)
	if err != nil {
		return err
	}
	assisted, err := inspectionProtectsLogs(ctx, tx, id)
	if err != nil {
		return err
	}
	if !terminal(r.Status) || r.Origin.NativeUID() != proof.WorkflowUID || assisted {
		return refuse(purgeProtected, nil)
	}
	if err := s.purgeStep("handoff.before-update"); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE runs SET archive_handoff=? WHERE id=? AND archive_generation=? AND archive_unknown=0 AND NOT EXISTS(SELECT 1 FROM purge WHERE run_id=?)`, encode(proof), id, proof.Generation, id)
	if err != nil {
		return databaseError(err)
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return refuse(purgeReceiptChanged, err)
	}
	return s.purgeStep("handoff.after-update")
}
