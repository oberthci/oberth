package store

import (
	"context"
	"database/sql"
)

// LogProtectionSnapshot reads affirmative protection once for an installation
// preview. It uses the existing admin/audit pool so concurrent previews cannot
// occupy general readers, and releases its snapshot before filesystem traversal.
// Missing IDs remain unclassified, never reclaimable.
// Purge authorization still checks retainedLogProtection in its writer transaction.
func (s *Store) LogProtectionSnapshot(ctx context.Context) (map[string]bool, error) {
	rows, err := s.auditReaders.QueryContext(ctx, logProtectionSnapshotSQL)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	protected := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, databaseError(err)
		}
		protected[id] = true
	}
	return protected, databaseError(rows.Err())
}

// Walk from blockers toward their ancestors by the unique run identity, rather
// than searching every run's descendants with run_ref. UNION visits each blocked
// identity once, including shared ancestors. CROSS JOIN keeps the seed scan
// child-first; reversing it makes same-ref histories quadratic. No event or
// admission body is read.
const logProtectionSnapshotSQL = `WITH RECURSIVE blocked(id) AS (
SELECT run_id FROM obligations WHERE value<>''
UNION SELECT run_id FROM publications WHERE status='pending'
UNION SELECT run_id FROM promotions WHERE status='pending'
UNION SELECT json_extract(value,'$.source_run_id') FROM promotions WHERE status='pending'
UNION SELECT parent.id FROM runs child CROSS JOIN runs parent
ON parent.id=json_extract(child.origin,'$.resumed_from') AND parent.repo_id=child.repo_id AND parent.ref=child.ref
WHERE parent.id<>child.id AND (COALESCE(json_extract(child.origin,'$.assist_requested'),0)
OR child.archive_unknown<>0 OR child.archive_handoff='')
UNION SELECT parent.id FROM blocked b JOIN runs child ON child.id=b.id JOIN runs parent
ON parent.id=json_extract(child.origin,'$.resumed_from') AND parent.repo_id=child.repo_id AND parent.ref=child.ref
)
SELECT r.id FROM blocked b JOIN runs r ON r.id=b.id
UNION SELECT id FROM runs WHERE status NOT IN ('passed','failed','cancelled')
OR COALESCE(json_extract(origin,'$.assist_requested'),0)`

// LogProtection reports current durable blockers through the existing retention
// owner. It grants no authority to delete, even when no current blocker exists.
func (s *Store) LogProtection(ctx context.Context, id string) (string, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	r, err := readRun(ctx, tx, id, false)
	if err != nil {
		return "", err
	}
	return retainedLogProtection(ctx, tx, r)
}
