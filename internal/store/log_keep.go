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
// are retained; all joins stay inside one repository. Every delivery after an
// object's latest tenure carries another object, so the ref's latest delivery
// before the cutoff decides replacement in one grouped pass, not one scan per proof.
const proofLogProtectionSQL = `WITH delivered AS (
 SELECT repo_id, run_id, value, json_extract(value,'$.ref') AS ref,
 json_extract(value,'$.object_sha') AS object, rtrim(json_extract(value,'$.updated_at'),'Z') AS at
 FROM publications WHERE status='delivered'
), landed AS (
 SELECT d.repo_id, d.run_id, d.ref, d.object, p.value AS promotion
 FROM delivered d JOIN promotions p ON p.repo_id=d.repo_id
 AND p.id=json_extract(d.value,'$.promotion_id')
 WHERE p.status='passed' AND d.ref=json_extract(p.value,'$.target_ref')
 AND d.object=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')
), tenures AS (
 SELECT repo_id, ref, object, max(at) AS head_at FROM delivered GROUP BY repo_id, ref, object
), replaced AS (
 SELECT repo_id, ref, max(at) AS last_at FROM delivered WHERE at<=? GROUP BY repo_id, ref
), kept AS (
 SELECT l.* FROM landed l JOIN tenures t ON t.repo_id=l.repo_id AND t.ref=l.ref AND t.object=l.object
 LEFT JOIN replaced x ON x.repo_id=l.repo_id AND x.ref=l.ref
 WHERE x.last_at IS NULL OR x.last_at<=t.head_at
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
