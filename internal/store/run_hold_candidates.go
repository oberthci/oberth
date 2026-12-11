package store

import (
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// Active and unfinished runs remain eligible regardless of their age. Finished
// terminal runs are ordered by the same exact UTC timestamp as the live window.
const holdCandidateFinish = `CASE WHEN status IN ('queued','running') THEN NULL ELSE rtrim(json_extract(summary,'$.finished_at'),'Z') END`

const holdCandidateIndex = `CREATE INDEX run_hold_candidates ON runs(` + holdCandidateFinish + `,sequence);`

func holdCandidateSource(f stateport.RunFilter) (string, []any) {
	// Active already implies the entire window predicate. Keep Running on its
	// status index without enumerating recent terminal candidates.
	if f.HoldFinishedSince == nil || f.Active {
		return "", nil
	}
	query := `(SELECT sequence FROM runs INDEXED BY run_hold_candidates WHERE ` + holdCandidateFinish + ` IS NULL
UNION ALL SELECT sequence FROM runs INDEXED BY run_hold_candidates WHERE ` + holdCandidateFinish + `>=?) AS hold_candidates
CROSS JOIN runs ON runs.sequence=hold_candidates.sequence JOIN repositories ON repositories.id=runs.repo_id`
	return query, []any{strings.TrimSuffix(f.HoldFinishedSince.UTC().Format(time.RFC3339Nano), "Z")}
}
