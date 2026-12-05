package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) IssueDeliveries(ctx context.Context, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	if len(branches) > stateport.RunPageLimit {
		return nil, refuse(invalid, nil)
	}
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	return issueDeliveries(ctx, tx, branches)
}

type deliveryCommit struct{ repo, sha string }
type deliveryPromotion struct {
	repo, id, ref, target, result, base, source string
	created                                     sql.NullFloat64
	landed                                      bool
}

// Read each evidence row once. Walk only recorded promotion edges backwards
// from delivered releases; previous ref SHAs never establish ancestry.
func issueDeliveries(ctx context.Context, tx *sql.Tx, branches []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	out := map[stateport.IssueBranch]string{}
	if len(branches) == 0 {
		return out, nil
	}
	repos := map[string]bool{}
	for _, b := range branches {
		repos[b.Repo] = true
		out[b] = "none"
	}
	repoNames := []string{}
	for repo := range repos {
		repoNames = append(repoNames, repo)
	}
	promotions, err := deliveryPromotions(ctx, tx, repoNames)
	if err != nil {
		return nil, err
	}
	released, err := deliveryPublications(ctx, tx, repoNames, promotions)
	if err != nil {
		return nil, err
	}
	newest := deliveryDates(promotions, released)
	floors, err := deliveryFloors(ctx, tx, branches)
	if err != nil {
		return nil, err
	}
	for _, b := range branches {
		d := newest[[2]string{b.Repo, b.Ref}]
		floor, ok := floors[b.IssueID]
		if b.IssueID != 0 && !ok {
			continue
		}
		out[b] = d.after(floor, b.IssueID == 0)
	}
	return out, nil
}

func deliveryPromotions(ctx context.Context, tx *sql.Tx, repos []string) (map[string]*deliveryPromotion, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.canonical,p.id,json_extract(p.value,'$.source_ref'),json_extract(p.value,'$.target_ref'),json_extract(p.value,'$.result_sha'),json_extract(p.value,'$.base_sha'),json_extract(p.value,'$.source_sha'),
 (SELECT julianday(json_extract(first.summary,'$.created_at')) FROM runs first INDEXED BY run_commit
 WHERE first.repo_id=p.repo_id AND json_extract(first.summary,'$.commit_sha')=json_extract(p.value,'$.source_sha')
 AND EXISTS(SELECT 1 FROM runs source WHERE source.id=json_extract(p.value,'$.source_run_id') AND source.repo_id=p.repo_id AND json_extract(source.summary,'$.commit_sha')=json_extract(p.value,'$.source_sha'))
 ORDER BY first.sequence LIMIT 1)
 FROM promotions p JOIN repositories r ON r.id=p.repo_id WHERE p.status='passed' AND r.canonical IN (SELECT value FROM json_each(?))`, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]*deliveryPromotion{}
	for rows.Next() {
		p := &deliveryPromotion{}
		if err = rows.Scan(&p.repo, &p.id, &p.ref, &p.target, &p.result, &p.base, &p.source, &p.created); err != nil {
			return nil, databaseError(err)
		}
		out[p.id] = p
	}
	return out, databaseError(rows.Err())
}

func deliveryPublications(ctx context.Context, tx *sql.Tx, repos []string, promotions map[string]*deliveryPromotion) (map[deliveryCommit]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.canonical,coalesce(json_extract(p.value,'$.promotion_id'),''),coalesce(json_extract(p.value,'$.ref'),''),coalesce(json_extract(p.value,'$.commit_sha'),''),coalesce(json_extract(p.value,'$.object_sha'),''),coalesce(json_extract(p.value,'$.release.commit_sha'),'') FROM publications p NOT INDEXED JOIN repositories r ON r.id=p.repo_id WHERE p.status='delivered' AND r.canonical IN (SELECT value FROM json_each(?))`, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	released := map[deliveryCommit]bool{}
	for rows.Next() {
		var repo, id, ref, commit, object, release string
		if err = rows.Scan(&repo, &id, &ref, &commit, &object, &release); err != nil {
			return nil, databaseError(err)
		}
		if release != "" {
			released[deliveryCommit{repo, release}] = true
		}
		if p := promotions[id]; p != nil && p.repo == repo && p.target == ref && p.result == commit && p.result == object {
			p.landed = true
		}
	}
	return released, databaseError(rows.Err())
}

func deliveryFloors(ctx context.Context, tx *sql.Tx, branches []stateport.IssueBranch) (map[int64]float64, error) {
	ids := []int64{}
	for _, b := range branches {
		if b.IssueID > 0 {
			ids = append(ids, b.IssueID)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,repo,json_extract(value,'$.branch'),max(julianday(json_extract(value,'$.created_at')),coalesce(julianday(json_extract(value,'$.reopened_at')),0)) FROM issues WHERE id IN (SELECT value FROM json_each(?)) AND json_extract(value,'$.kind')='manual'`, encode(ids))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	wanted := map[stateport.IssueBranch]bool{}
	for _, b := range branches {
		wanted[b] = true
	}
	floors := map[int64]float64{}
	for rows.Next() {
		var b stateport.IssueBranch
		var at sql.NullFloat64
		if err = rows.Scan(&b.IssueID, &b.Repo, &b.Ref, &at); err != nil {
			return nil, databaseError(err)
		}
		if b.Ref != "" && !strings.HasPrefix(b.Ref, "refs/") {
			b.Ref = "refs/heads/" + b.Ref
		}
		if at.Valid && wanted[b] {
			floors[b.IssueID] = at.Float64
		}
	}
	return floors, databaseError(rows.Err())
}

const issueDeliveryBudget = 250 * time.Millisecond

type deliveryDate struct {
	landed, released       float64
	anyLanded, anyReleased bool
}

func deliveryDates(promotions map[string]*deliveryPromotion, released map[deliveryCommit]bool) map[[2]string]deliveryDate {
	releaseAncestors(promotions, released)
	// Newest landed/released source times suffice for every issue on a branch.
	newest := map[[2]string]deliveryDate{}
	for _, p := range promotions {
		if !p.landed {
			continue
		}
		key := [2]string{p.repo, p.ref}
		d := newest[key]
		d.anyLanded = true
		d.landed = max(d.landed, p.created.Float64)
		if released[deliveryCommit{p.repo, p.result}] {
			d.anyReleased = true
			d.released = max(d.released, p.created.Float64)
		}
		newest[key] = d
	}
	return newest
}

func releaseAncestors(promotions map[string]*deliveryPromotion, released map[deliveryCommit]bool) {
	edges := map[deliveryCommit][]deliveryCommit{}
	for _, p := range promotions {
		key := deliveryCommit{p.repo, p.result}
		for _, sha := range []string{p.base, p.source} {
			if sha != "" {
				edges[key] = append(edges[key], deliveryCommit{p.repo, sha})
			}
		}
	}
	queue := []deliveryCommit{}
	for c := range released {
		queue = append(queue, c)
	}
	for len(queue) > 0 {
		c := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, parent := range edges[c] {
			if !released[parent] {
				released[parent] = true
				queue = append(queue, parent)
			}
		}
	}
}

func (d deliveryDate) after(floor float64, unfloored bool) string {
	if unfloored && d.anyReleased || d.released > floor {
		return "released"
	}
	if unfloored && d.anyLanded || d.landed > floor {
		return "landed"
	}
	return "none"
}
