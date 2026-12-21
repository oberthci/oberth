package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/logcontract"
)

// LogRetentionCandidates returns finished, handed-off archives, unprotected first
// then proof-protected, oldest first within each group. Canonical UTC finish
// times sort fractionally after stripping Z.
// Eligibility is separate from byte accounting: protected bodies still consume
// the budget. The writer rechecks protection before authorizing an eviction.
func (s *Store) LogRetentionCandidates(ctx context.Context) ([]string, error) {
	rows, err := s.auditReaders.QueryContext(ctx, `SELECT r.id FROM runs r
 WHERE r.status IN ('passed','failed','cancelled') AND r.archive_handoff<>'' AND r.archive_unknown=0
 AND json_extract(r.summary,'$.finished_at') IS NOT NULL
 AND json_extract(r.summary,'$.finished_at') NOT IN ('','0001-01-01T00:00:00Z')
 AND NOT EXISTS(SELECT 1 FROM purge p WHERE p.run_id=r.id)
 AND r.id NOT IN (`+logProtectionSnapshotSQL+`)
 ORDER BY r.id IN (SELECT id FROM (`+proofLogProtectionSQL+`)),
 rtrim(json_extract(r.summary,'$.finished_at'),'Z'),r.sequence`, s.proofLogCutoffs()...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, databaseError(err)
		}
		ids = append(ids, id)
	}
	return ids, databaseError(rows.Err())
}

// BeginArchiveTrim commits the dependency fence before the file owner can unlink.
// A failed or interrupted unlink retains the fence; retries reuse the same proof.
func (s *Store) BeginArchiveTrim(ctx context.Context, id string) (*logcontract.ArchiveProof, error) {
	if err := s.purgeStep("trim.before-acquire"); err != nil {
		return nil, err
	}
	var proof *logcontract.ArchiveProof
	err := s.observe(ctx, func(tx *sql.Tx) error {
		var handoff string
		var unknown, purged bool
		if err := tx.QueryRowContext(ctx, `SELECT archive_handoff,archive_unknown,
 EXISTS(SELECT 1 FROM purge WHERE run_id=runs.id) FROM runs WHERE id=?`, id).Scan(&handoff, &unknown, &purged); err != nil {
			return databaseError(err)
		}
		if handoff == "" || unknown || purged {
			return unchanged{}
		}
		if err := purgeable(ctx, tx, id); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(handoff), &proof); err != nil || proof == nil || !validArchiveProof(*proof) {
			return undecodable(archiveRecord, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE runs SET archive_trimmed=1 WHERE id=?`, id); err != nil {
			return databaseError(err)
		}
		return s.purgeStep("trim.after-fence")
	})
	if err != nil {
		return nil, err
	}
	return proof, nil
}
