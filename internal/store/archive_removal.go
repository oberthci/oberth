package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/logcontract"
)

// The existing snapshot column holds the immutable transfer and bounded mutable
// removal progress. Updating progress never rewrites Proof or Infrastructure.
type archivePurgeRecord struct {
	logcontract.ArchiveSnapshot
	Removal *logcontract.ArchiveRemoval `json:"removal,omitempty"`
}

func durableArchiveRemoval(progress *logcontract.ArchiveRemoval) bool {
	return progress != nil && progress.DirectorySynced && progress.RemainingKnown && !progress.BodyRemaining && !progress.IndexRemaining && progress.Reason == ""
}

func (s *Store) RecordArchiveRemoval(ctx context.Context, id, receipt string, progress logcontract.ArchiveRemoval) error {
	// A pre-removal refusal observed no names and must preserve earlier facts.
	if progress == (logcontract.ArchiveRemoval{}) {
		return nil
	}
	if progress.RemovedLogical < 0 || len(progress.Reason) > 40 || progress.DirectorySynced && !durableArchiveRemoval(&progress) {
		return refuse(invalid, nil)
	}
	return s.purgeOperation("removal", func() error {
		return s.saveArchiveRemoval(ctx, id, receipt, progress)
	})
}

func loadArchivePurgeRecord(ctx context.Context, tx *sql.Tx, id, receipt string) (archivePurgeRecord, bool, error) {
	var saved, previous string
	var completed bool
	var record archivePurgeRecord
	if err := tx.QueryRowContext(ctx, `SELECT receipt,snapshot,completed FROM purge WHERE run_id=?`, id).Scan(&previous, &saved, &completed); err != nil {
		return record, completed, databaseError(err)
	}
	if previous != receipt {
		return record, completed, refuse(purgeReceiptChanged, nil)
	}
	if err := json.Unmarshal([]byte(saved), &record); err != nil || !validArchiveSnapshot(record.ArchiveSnapshot) {
		return record, completed, undecodable(archiveRecord, err)
	}
	return record, completed, nil
}

func (s *Store) saveArchiveRemoval(ctx context.Context, id, receipt string, progress logcontract.ArchiveRemoval) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		if err := s.purgeStep("removal.after-acquire"); err != nil {
			return err
		}
		record, completed, err := loadArchivePurgeRecord(ctx, tx, id, receipt)
		if err != nil {
			return err
		}
		if completed {
			return unchanged{}
		}
		if !record.Proof.PurgeMetadataFits(id, receipt) {
			return refuse(invalid, nil)
		}
		if progress.RemovedLogical > record.Proof.Body.Logical+record.Proof.Index.Logical {
			return refuse(invalid, nil)
		}
		if err := s.purgeStep("removal.before-update"); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE purge SET snapshot=json_set(snapshot,'$.removal',json(?)) WHERE run_id=? AND receipt=?`, encode(progress), id, receipt)
		if err != nil {
			return databaseError(err)
		}
		return s.purgeStep("removal.after-update")
	})
}
