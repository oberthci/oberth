package store

import "context"

// LogRetentionCandidates returns only finished, handed-off archives in finish
// order. Store finish times are canonical UTC; stripping Z preserves fractional ordering.
// Active, unknown and transferred archives cannot authorize body eviction.
func (s *Store) LogRetentionCandidates(ctx context.Context) ([]string, error) {
	rows, err := s.auditReaders.QueryContext(ctx, `SELECT r.id FROM runs r
 WHERE r.status IN ('passed','failed','cancelled') AND r.archive_handoff<>'' AND r.archive_unknown=0
 AND json_extract(r.summary,'$.finished_at') IS NOT NULL
 AND json_extract(r.summary,'$.finished_at') NOT IN ('','0001-01-01T00:00:00Z')
 AND NOT EXISTS(SELECT 1 FROM purge p WHERE p.run_id=r.id)
 ORDER BY rtrim(json_extract(r.summary,'$.finished_at'),'Z'),r.sequence`)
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
