package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type ArchiveTransfer struct {
	RunID, Receipt string
	Snapshot       logcontract.ArchiveSnapshot
}

func validArchiveProof(p logcontract.ArchiveProof) bool {
	digest, err := hex.DecodeString(p.Digest)
	return err == nil && len(digest) == 32 && p.Version == logcontract.ArchiveVersion && p.Generation > 0 && p.WorkflowUID != "" && len(encode(p)) <= logcontract.MaxArchiveMetadataBytes && validArchiveFiles(p)
}

func validArchiveFiles(p logcontract.ArchiveProof) bool {
	if !p.Index.Present || p.Empty && p.Body.Present {
		return false
	}
	for _, f := range []logcontract.ArchiveFile{p.Body, p.Index} {
		if f.Logical < 0 || f.Allocated < 0 {
			return false
		}
	}
	return true
}

func validArchiveSnapshot(s logcontract.ArchiveSnapshot) bool {
	if !validArchiveProof(s.Proof) || len(s.Infrastructure) > logcontract.MaxInfrastructureBytes || len(encode(s)) > logcontract.MaxInfrastructureBytes+logcontract.MaxArchiveMetadataBytes {
		return false
	}
	var entries []json.RawMessage
	return json.Unmarshal(s.Infrastructure, &entries) == nil && entries != nil && len(entries) <= logcontract.MaxInfrastructureRecords
}

// BeginArchivePurge is the atomic ownership transfer. No file owner is called
// here; the caller must retain its transient seal while resolving the commit.
func (s *Store) BeginArchivePurge(ctx context.Context, a stateport.Action, in ArchiveTransfer) error {
	if in.Receipt == "" || len(a.Reason) > 4096 || !validArchiveSnapshot(in.Snapshot) || !in.Snapshot.Proof.PurgeMetadataFits(in.RunID, in.Receipt) {
		return refuse(invalid, nil)
	}
	if err := s.purgeStep("begin.before-acquire"); err != nil {
		return err
	}
	return s.change(ctx, mutation{a.Actor, "logs.purge.begin", "run", in.RunID, map[string]string{"receipt": in.Receipt, "reason": a.Reason}}, func(tx *sql.Tx) error {
		return s.beginArchiveTransfer(ctx, tx, in)
	}, a.Events...)
}

func transferredArchive(ctx context.Context, tx *sql.Tx, in ArchiveTransfer) error {
	var receipt, snapshot string
	var completed bool
	err := tx.QueryRowContext(ctx, `SELECT receipt,completed,snapshot FROM purge WHERE run_id=?`, in.RunID).Scan(&receipt, &completed, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return databaseError(err)
	}
	if receipt != in.Receipt {
		return refuse(purgeReceiptChanged, nil)
	}
	if snapshot != "" {
		var saved logcontract.ArchiveSnapshot
		if err := json.Unmarshal([]byte(snapshot), &saved); err != nil {
			return undecodable(archiveRecord, err)
		}
		if !reflect.DeepEqual(saved, in.Snapshot) {
			return refuse(purgeReceiptChanged, nil)
		}
		return unchanged{}
	}
	if completed {
		return refuse(purgeReceiptChanged, nil)
	}
	return nil // A legacy pending intent still requires the full handoff and checks.
}

func (s *Store) beginArchiveTransfer(ctx context.Context, tx *sql.Tx, in ArchiveTransfer) error {
	if err := s.purgeStep("begin.after-acquire"); err != nil {
		return err
	}
	if err := transferredArchive(ctx, tx, in); err != nil {
		return err
	}
	if err := s.purgeStep("begin.before-protection"); err != nil {
		return err
	}
	if err := purgeable(ctx, tx, in.RunID); err != nil {
		return err
	}
	if err := s.purgeStep("begin.after-protection"); err != nil {
		return err
	}

	return s.insertArchiveTransfer(ctx, tx, in)
}

func (s *Store) insertArchiveTransfer(ctx context.Context, tx *sql.Tx, in ArchiveTransfer) error {
	var generation int64
	var handoff string
	var unknown bool
	if err := tx.QueryRowContext(ctx, `SELECT archive_generation,archive_handoff,archive_unknown FROM runs WHERE id=?`, in.RunID).Scan(&generation, &handoff, &unknown); err != nil {
		return databaseError(err)
	}
	if unknown || generation != in.Snapshot.Proof.Generation || handoff != encode(in.Snapshot.Proof) {
		return refuse(purgeReceiptChanged, nil)
	}
	if err := s.purgeStep("begin.before-insert"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO purge(run_id,receipt,version,snapshot,begun_at) VALUES(?,?,?,?,?) ON CONFLICT(run_id) DO UPDATE SET version=excluded.version,snapshot=excluded.snapshot,begun_at=excluded.begun_at`, in.RunID, in.Receipt, logcontract.ArchiveVersion, encode(in.Snapshot), s.options.Clock().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return databaseError(err)
	}
	return s.purgeStep("begin.after-insert")
}
