package store

import (
	"context"
	"database/sql"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

const issueRunningQuery = `SELECT p.canonical,r.ref,coalesce(json_extract(r.origin,'$.actor'),'') FROM runs r INDEXED BY run_repo_status JOIN repositories p ON p.id=r.repo_id WHERE r.repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?))) AND r.status IN ('queued','running') ORDER BY r.sequence DESC`

// Read live runs once, scoped to visible issue repositories. A run is
// display evidence only: it never creates or extends a claimant's write fence.
func issueRunning(ctx context.Context, tx *sql.Tx, scope issueScope, facts []issueFact) (map[int64]string, error) {
	repos, byBranch, byID := issueRunKeys(scope, facts)
	out := map[int64]string{}
	if len(repos) == 0 {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, issueRunningQuery, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var repo, ref, actor string
		if err := rows.Scan(&repo, &ref, &actor); err != nil {
			return nil, databaseError(err)
		}
		for _, id := range byBranch[repo+"\x00"+ref] {
			if _, known := out[id]; !known {
				out[id] = actor
			}
		}
		ids, _ := model.FixBranchIssues(ref)
		for _, id := range ids {
			if byID[repo][id] {
				if _, known := out[id]; !known {
					out[id] = actor
				}
			}
		}
	}
	return out, databaseError(rows.Err())
}

func issueRunKeys(scope issueScope, facts []issueFact) ([]string, map[string][]int64, map[string]map[int64]bool) {
	repos := []string{}
	byBranch := map[string][]int64{}
	byID := map[string]map[int64]bool{}
	for _, f := range facts {
		if f.state != "open" || !f.visibleRepository(scope) {
			continue
		}
		if !slices.Contains(repos, f.repo) {
			repos = append(repos, f.repo)
		}
		if byID[f.repo] == nil {
			byID[f.repo] = map[int64]bool{}
		}
		byID[f.repo][f.id] = true
		if f.branch != "" {
			key := f.repo + "\x00" + model.IssueCodeRef(f.branch)
			byBranch[key] = append(byBranch[key], f.id)
		}
	}

	return repos, byBranch, byID
}
