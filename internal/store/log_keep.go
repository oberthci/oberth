package store

import (
	"context"
	"time"
)

// A review day covers the normal handoff to a reviewer. Seven days after a
// replacement covers a weekly investigation cycle without pinning history forever.
const (
	proofReviewWindow    = 24 * time.Hour
	promotionProofWindow = 7 * 24 * time.Hour
)

// Proof protection is eviction priority, not an archive safety fence. A delivered
// promotion is the authoritative protected-branch head: direct pushes to that
// branch are refused. Replacement after its latest head tenure starts grace. Failed
// and pending deliveries cannot replace that head. Both source and tested result
// are retained; all joins stay inside one repository.
const proofLogProtectionSQL = `WITH landed AS (
 SELECT d.repo_id, d.run_id, d.value, p.value AS promotion
 FROM publications d JOIN promotions p ON p.repo_id=d.repo_id
 AND p.id=json_extract(d.value,'$.promotion_id')
 WHERE d.status='delivered' AND p.status='passed'
 AND json_extract(d.value,'$.ref')=json_extract(p.value,'$.target_ref')
 AND json_extract(d.value,'$.object_sha')=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')
), proof_heads AS (
 SELECT l.*, (SELECT max(rtrim(json_extract(same.value,'$.updated_at'),'Z'))
 FROM publications same WHERE same.repo_id=l.repo_id AND same.status='delivered'
 AND json_extract(same.value,'$.ref')=json_extract(l.value,'$.ref')
 AND json_extract(same.value,'$.object_sha')=json_extract(l.value,'$.object_sha')) AS head_at
 FROM landed l
), kept AS (
 SELECT l.* FROM proof_heads l WHERE NOT EXISTS (
 SELECT 1 FROM publications newer WHERE newer.repo_id=l.repo_id AND newer.status='delivered'
 AND json_extract(newer.value,'$.ref')=json_extract(l.value,'$.ref') AND json_extract(newer.value,'$.object_sha')<>json_extract(l.value,'$.object_sha')
 AND rtrim(json_extract(newer.value,'$.updated_at'),'Z')>l.head_at
 AND rtrim(json_extract(newer.value,'$.updated_at'),'Z')<=?)
)
SELECT run_id AS id,'promoted proof protects logs' AS reason FROM kept WHERE run_id IS NOT NULL
UNION SELECT json_extract(promotion,'$.source_run_id'),'promoted proof protects logs' FROM kept
 WHERE coalesce(json_extract(promotion,'$.source_run_id'),'')<>''
UNION SELECT r.id,'branch review protects logs' FROM runs r JOIN receive_heads h
 ON h.repo_id=r.repo_id AND h.ref=r.ref AND h.deleted=0
 AND h.object_sha=json_extract(r.summary,'$.object_sha')
 WHERE r.status='passed' AND r.ref LIKE 'refs/heads/%'
 AND coalesce(json_extract(r.origin,'$.assisted'),0)=0
 AND coalesce(json_extract(r.origin,'$.hold_excluded'),0)=0
 AND coalesce(json_extract(r.origin,'$.resumed_from'),'')=''
 AND rtrim(json_extract(r.summary,'$.finished_at'),'Z')>?
 AND NOT EXISTS(SELECT 1 FROM landed l WHERE l.repo_id=r.repo_id
 AND (l.run_id=r.id OR json_extract(l.promotion,'$.source_run_id')=r.id))`

func (s *Store) proofLogCutoffs() []any {
	now := s.options.Clock().UTC()
	return []any{now.Add(-promotionProofWindow).Format("2006-01-02T15:04:05.999999999"), now.Add(-proofReviewWindow).Format("2006-01-02T15:04:05.999999999")}
}

// ProofLogsEvicted keeps the existing status warning truthful after enforcement
// and restart, using the durable trim fence rather than a process-only counter.
func (s *Store) ProofLogsEvicted(ctx context.Context) (bool, error) {
	var evicted bool
	err := s.auditReaders.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs r JOIN (`+proofLogProtectionSQL+`) p ON p.id=r.id WHERE r.archive_trimmed=1)`, s.proofLogCutoffs()...).Scan(&evicted)
	return evicted, databaseError(err)
}
