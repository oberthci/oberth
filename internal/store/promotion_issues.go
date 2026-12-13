package store

import (
	"context"
	"database/sql"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Resolve the exact repository's issues under the initiating actor's existing
// issue authority. Subjects never supply authority or rewrite authored issue data.
func (s *Store) promotionIssues(ctx context.Context, tx *sql.Tx, p model.Promotion) ([]int64, error) {
	if len(p.Commits) == 0 || !p.Caller.CanTouchRepository(p.Repo) {
		return nil, nil
	}
	subjectIDs, heads := promotionIssueEvidence(p.Commits)
	rows, err := tx.QueryContext(ctx, `SELECT i.id FROM issues i LEFT JOIN repositories r ON r.canonical=i.repo LEFT JOIN receive_heads h ON h.repo_id=r.id AND h.ref=json_extract(i.value,'$.branch') AND h.deleted=0 WHERE i.repo=? AND i.upstream=? AND i.state='open' AND json_extract(i.value,'$.kind')='manual' AND (i.id IN (SELECT value FROM json_each(?)) OR h.object_sha IN (SELECT value FROM json_each(?))) ORDER BY i.id LIMIT 11`, p.Repo, upstreamOf(p.Repo), encode(subjectIDs), encode(heads))
	if err != nil {
		return nil, databaseError(err)
	}
	candidates, err := promotionIssueCandidates(rows)
	if err != nil {
		return nil, err
	}
	if len(candidates) > 10 {
		return nil, nil
	}
	ids := []int64{}
	for _, id := range candidates {
		issue, err := readIssue(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		now := s.options.Clock()
		work, err := s.issueWork(ctx, tx, issueLeaseScope(issue.ID), now)
		if err != nil {
			return nil, err
		}
		lock := work[issue.ID]
		issue.Lock = &lock
		if (stateport.Action{Actor: p.Actor, Caller: p.Caller}).CheckIssueAttribution(issue, now) != nil {
			continue
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

func promotionIssueEvidence(commits map[string]string) ([]int64, []string) {
	subjects, branches := model.PromotionCommitIssues(commits)
	subjectIDs := []int64{}
	for id := range subjects {
		subjectIDs = append(subjectIDs, id)
	}
	heads := []string{}
	if branches {
		for sha := range commits {
			heads = append(heads, sha)
		}
	}
	return subjectIDs, heads
}

func promotionIssueCandidates(rows *sql.Rows) ([]int64, error) {
	ids := []int64{}
	err := deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var id int64
		err := rows.Scan(&id)
		ids = append(ids, id)
		return err
	})
	return ids, err
}
