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
 WHERE ` + proofLandingMatchSQL + `
), tenures AS (
 SELECT repo_id, ref, object, max(at) AS head_at FROM delivered GROUP BY repo_id, ref, object
), replaced AS (
 SELECT repo_id, ref, max(at) AS last_at FROM delivered WHERE at<=?1 GROUP BY repo_id, ref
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
 WHERE ` + proofReviewMatchSQL + `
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
	err := s.auditReaders.QueryRowContext(ctx, proofLogsEvictedSQL, s.proofLogCutoffs()...).Scan(&evicted)
	return evicted, databaseError(err)
}

// Only durable trim fences need the proof question. The run flags are scanned
// without decoding summaries. An installation over its budget trims most runs,
// so the one-run question is asked only of trimmed runs that can hold a proof:
// a landing of their own, a passed promotion's source, or a finish inside the
// review day. Each is necessary for a reason, so the answer is unchanged.
const proofLogsEvictedSQL = `SELECT EXISTS(SELECT 1 FROM runs me
 WHERE me.archive_trimmed=1 AND (EXISTS(SELECT 1 FROM publications d WHERE d.status='delivered' AND d.run_id=me.id
 AND coalesce(json_extract(d.value,'$.promotion_id'),'')<>'')
 OR me.id IN (SELECT json_extract(value,'$.source_run_id') FROM promotions WHERE status='passed')
 OR me.sequence IN (SELECT sequence FROM runs INDEXED BY run_hold_candidates WHERE ` + holdCandidateFinish + `>?2))
 AND (` + oneRunProofLogProtectionSQL + `)<>'')`

const proofLandingMatchSQL = `p.status='passed' AND json_extract(d.value,'$.ref')=json_extract(p.value,'$.target_ref')
 AND json_extract(d.value,'$.object_sha')=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')`

const proofReviewMatchSQL = `r.status='passed' AND r.ref LIKE 'refs/heads/%'
 AND coalesce(json_extract(r.origin,'$.assisted'),0)=0
 AND coalesce(json_extract(r.origin,'$.hold_excluded'),0)=0
 AND coalesce(json_extract(r.origin,'$.resumed_from'),'')=''
 AND rtrim(json_extract(r.summary,'$.finished_at'),'Z')>?2`

// me is the single outer run. Result publications seek publication_status;
// source promotions have no source-run index, so they are walked once, without
// reading publications for nonmatches. Delivery history is confined to each
// matching landing's repository and ref through publication_branch_delivery.
const oneRunProofLogProtectionSQL = `WITH landed AS (
 SELECT d.repo_id, json_extract(d.value,'$.ref') AS ref, json_extract(d.value,'$.object_sha') AS object
 FROM publications d JOIN promotions p ON p.repo_id=d.repo_id AND p.id=json_extract(d.value,'$.promotion_id')
 WHERE d.status='delivered' AND d.run_id=me.id AND ` + proofLandingMatchSQL + `
 UNION ALL
 SELECT d.repo_id, json_extract(d.value,'$.ref'), json_extract(d.value,'$.object_sha')
 FROM promotions p CROSS JOIN publications d
 ON d.status='delivered' AND d.repo_id=p.repo_id
 AND json_extract(d.value,'$.ref')=json_extract(p.value,'$.target_ref')
 AND json_extract(d.value,'$.promotion_id')=p.id
 WHERE p.repo_id=me.repo_id AND json_extract(p.value,'$.source_run_id')=me.id
 AND ` + proofLandingMatchSQL + `
), judged AS (
 SELECT (SELECT max(rtrim(json_extract(t.value,'$.updated_at'),'Z')) FROM publications t WHERE t.status='delivered'
  AND t.repo_id=l.repo_id AND json_extract(t.value,'$.ref')=l.ref AND json_extract(t.value,'$.object_sha')=l.object) AS head_at,
 (SELECT max(rtrim(json_extract(x.value,'$.updated_at'),'Z')) FROM publications x WHERE x.status='delivered'
  AND x.repo_id=l.repo_id AND json_extract(x.value,'$.ref')=l.ref AND rtrim(json_extract(x.value,'$.updated_at'),'Z')<=?1) AS last_at
 FROM landed l
)
SELECT CASE
WHEN max(last_at IS NULL OR last_at<=head_at) THEN 'promoted proof protects logs'
WHEN count(*)=0 AND EXISTS(SELECT 1 FROM runs r JOIN receive_heads h
 ON h.repo_id=r.repo_id AND h.ref=r.ref AND h.deleted=0
 AND h.object_sha=json_extract(r.summary,'$.object_sha')
 WHERE r.id=me.id AND ` + proofReviewMatchSQL + `) THEN 'branch review protects logs'
ELSE '' END FROM judged`
