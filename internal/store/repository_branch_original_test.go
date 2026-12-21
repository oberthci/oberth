package store

import "github.com/oberthci/oberth/internal/stateport"

// Frozen release-head selection from fa5473255; deliveries and direct runs
// retain an independent oracle for ranking, filtering and cursor comparisons.
func originalRepositoryBranchSelection(f stateport.RunFilter, before int64) (string, []any) {
	direct, args := runPredicateFor(f, "candidate")
	promoted := f
	promoted.Ref, promoted.CurrentRefs = "", false
	landing, landingArgs := runPredicateFor(promoted, "candidate")
	args = append(append(args, f.Ref), landingArgs...)
	query := `WITH results(repo_id, sequence, at, landed) AS (
 SELECT runs.repo_id,runs.sequence,rtrim(json_extract(runs.summary,'$.created_at'),'Z'),0
 FROM repositories JOIN runs ON runs.sequence=(
   SELECT candidate.sequence FROM runs AS candidate
   WHERE candidate.repo_id=repositories.id AND ` + direct + ` ORDER BY candidate.sequence DESC LIMIT 1
 )
 UNION ALL
 SELECT candidate.repo_id,candidate.sequence,rtrim(json_extract(d.value,'$.updated_at'),'Z'),1
 FROM publications d
 JOIN repositories ON repositories.id=d.repo_id
 JOIN promotions p ON p.repo_id=d.repo_id AND p.id=json_extract(d.value,'$.promotion_id')
 JOIN runs candidate ON candidate.id=d.run_id AND candidate.repo_id=d.repo_id
 WHERE d.status='delivered' AND p.status='passed' AND candidate.status='passed'
 AND json_extract(d.value,'$.ref')=?
 AND json_extract(d.value,'$.ref')=json_extract(p.value,'$.target_ref')
 AND json_extract(d.value,'$.object_sha')=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')
 AND NOT EXISTS (SELECT 1 FROM receive_heads h
   WHERE h.repo_id=d.repo_id AND h.ref=json_extract(d.value,'$.ref') AND h.deleted=1)
 AND ` + landing + `
), ranked AS (
 SELECT sequence,row_number() OVER (PARTITION BY repo_id ORDER BY at DESC,landed,sequence DESC) AS position
 FROM results
)
SELECT sequence AS page_sequence FROM ranked WHERE position=1`
	f.Before = before
	return runPageQuery(query, args, f, "sequence")
}
