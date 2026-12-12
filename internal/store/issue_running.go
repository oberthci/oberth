package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/model"
)

const issueRunningQuery = `SELECT p.canonical,r.ref FROM runs r INDEXED BY run_repo_status JOIN repositories p ON p.id=r.repo_id WHERE r.repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?))) AND r.status IN ('queued','running') AND json_extract(r.origin,'$.trigger')='branch'`

// Read live branch runs once, scoped to visible issue repositories. A run is
// display evidence only: it never creates or extends a claimant's write fence.
func issueRunning(ctx context.Context, tx *sql.Tx, scope issueScope, facts []issueFact) (map[int64]bool, error) {
	repos, byBranch, byID := issueRunKeys(scope, facts)
	out := map[int64]bool{}
	if len(repos) == 0 {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, issueRunningQuery, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var repo, ref string
		if err := rows.Scan(&repo, &ref); err != nil {
			return nil, databaseError(err)
		}
		for _, id := range byBranch[repo+"\x00"+ref] {
			out[id] = true
		}
		ids, _ := model.FixBranchIssues(ref)
		for _, id := range ids {
			if byID[repo][id] {
				out[id] = true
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
			key := f.repo + "\x00" + "refs/heads/" + strings.TrimPrefix(f.branch, "refs/heads/")
			byBranch[key] = append(byBranch[key], f.id)
		}
	}

	return repos, byBranch, byID
}
