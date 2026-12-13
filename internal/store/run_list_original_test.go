package store

import "github.com/oberthci/oberth/internal/stateport"

// Frozen v0.30.47 query shape for differential and cost removal controls.
// Predicate, source and cursor rules are unchanged by this optimization.
const originalHistoryColumns = `repo_id,sequence,revision,summary,origin,release,step_count,steps_planned_exact,
steps_pending,steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,steps_unknown,has_admission,advice_admission,default_branch_ref`

func originalRunListQuery(f stateport.RunFilter, before int64) (string, []any) {
	latest := f.LatestRepository || f.Latest && !f.CurrentRefs
	if latest && (f.HoldFinishedSince == nil || f.Active) {
		return originalLatestRunQuery(f, before)
	}
	predicate, args := runPredicate(f)
	source, sourceArgs := runReadSource(f)
	args = append(sourceArgs, args...)
	group, projection := "repo_id", ""
	if latest && !f.LatestRepository {
		group += ",group_ref"
		projection = ",runs.ref AS group_ref"
	}
	query := `WITH filtered AS(SELECT runs.repo_id,runs.sequence,runs.revision,` + qualifiedRunSummary + ` AS summary,runs.origin,runs.release,runs.step_count,
runs.steps_planned_exact,runs.steps_pending,runs.steps_queued,runs.steps_running,runs.steps_passed,runs.steps_failed,
runs.steps_skipped,runs.steps_unknown,runs.admission IS NOT NULL AS has_admission,` + runAdviceAdmission + ` AS advice_admission,` + runDefaultBranch + ` AS default_branch_ref` + projection + `
FROM ` + source + ` WHERE ` + predicate + `) SELECT ` + originalHistoryColumns + ` FROM filtered WHERE 1`
	if latest {
		query += " AND sequence IN (SELECT max(sequence) FROM filtered GROUP BY " + group + ")"
	}
	f.Before = before
	return runPageQuery(query, args, f, "sequence")
}

// Seek one matching sequence per repository or ref before loading any payload.
// Filters belong inside the seek; the cursor belongs outside so an older run
// cannot replace a group's latest run on the next page.
func originalLatestRunQuery(f stateport.RunFilter, before int64) (string, []any) {
	predicate, args := runPredicateFor(f, "candidate")
	groups, ref := "", ""
	if !f.LatestRepository {
		scope, scopeArgs := scopePredicate("repositories.canonical", f.Repositories)
		groups = ` JOIN (SELECT DISTINCT runs.repo_id,runs.ref FROM runs JOIN repositories ON repositories.id=runs.repo_id WHERE ` + scope + `) AS groups ON groups.repo_id=repositories.id`
		ref = ` AND candidate.ref=groups.ref`
		args = append(scopeArgs, args...)
	}
	query := `SELECT runs.repo_id,runs.sequence,runs.revision,` + qualifiedRunSummary + `,runs.origin,runs.release,runs.step_count,
runs.steps_planned_exact,runs.steps_pending,runs.steps_queued,runs.steps_running,runs.steps_passed,runs.steps_failed,
runs.steps_skipped,runs.steps_unknown,runs.admission IS NOT NULL,` + runAdviceAdmission + `,` + runDefaultBranch + `
FROM repositories` + groups + ` JOIN runs ON runs.sequence=(SELECT candidate.sequence FROM runs AS candidate
WHERE candidate.repo_id=repositories.id` + ref + ` AND ` + predicate + ` ORDER BY candidate.sequence DESC LIMIT 1) WHERE 1`
	f.Before = before
	return runPageQuery(query, args, f, "runs.sequence")
}

// Current query shape for SQL differential and work controls.
func runListQuery(f stateport.RunFilter, before int64) (string, []any) {
	page, args := runListSelection(f, before)
	return runHistoryQuery(page, f.Newer), args
}
