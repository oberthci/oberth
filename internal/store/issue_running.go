package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
)

const issueRunningQuery = `SELECT p.canonical,r.ref,r.id,coalesce(json_extract(r.origin,'$.actor'),''),coalesce(m.issue_ids,'[]') FROM runs r INDEXED BY run_repo_status JOIN repositories p ON p.id=r.repo_id LEFT JOIN run_issue_mentions m ON m.run_id=r.id WHERE r.repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?))) AND r.status IN ('queued','running') ORDER BY r.sequence DESC`

type issueRun struct{ id, actor string }

// Read live runs once, scoped to visible issue repositories. A run is
// display evidence only: it never creates or extends a claimant's write fence.
func issueRunning(ctx context.Context, tx *sql.Tx, scope issueScope, facts []issueFact) (map[int64]issueRun, error) {
	repos, byBranch, byID := issueRunKeys(scope, facts)
	out := map[int64]issueRun{}
	if len(repos) == 0 {
		return out, nil
	}
	rows, err := tx.QueryContext(ctx, issueRunningQuery, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var repo, ref, raw string
		var run issueRun
		if err := rows.Scan(&repo, &ref, &run.id, &run.actor, &raw); err != nil {
			return nil, databaseError(err)
		}
		var mentions []int64
		if err := json.Unmarshal([]byte(raw), &mentions); err != nil {
			return nil, undecodable(runRecord, err)
		}
		run.record(mentions, byID[repo], out)
		run.id = "" // The branch already supplies its own activity.
		fixIDs, _ := model.FixBranchIssues(ref)
		run.record(byBranch[repo+"\x00"+ref], byID[repo], out)
		run.record(fixIDs, byID[repo], out)
	}
	return out, databaseError(rows.Err())
}

func (r issueRun) record(ids []int64, visible map[int64]bool, newest map[int64]issueRun) {
	for _, id := range ids {
		if _, known := newest[id]; !known && visible[id] {
			newest[id] = r
		}
	}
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
