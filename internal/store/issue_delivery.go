package store

import (
	"context"
	"database/sql"
	"time"
)

type deliveryCommit struct{ repo, sha string }
type deliveryPromotion struct {
	repo, id, ref, target, result, base, source string
	created                                     sql.NullFloat64
	landed                                      bool
}

func deliveryPromotions(ctx context.Context, tx *sql.Tx, repos, ids []string) (map[string]*deliveryPromotion, error) {
	filter, args := "", []any{encode(repos)}
	if ids != nil {
		filter = " AND id IN (SELECT value FROM json_each(?))"
		args = append(args, encode(ids))
	}
	rows, err := tx.QueryContext(ctx, `WITH p AS MATERIALIZED (SELECT repo_id,id,jsonb(value) value FROM promotions WHERE status='passed' AND repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?)))`+filter+`) SELECT r.canonical,p.id,json_extract(p.value,'$.source_ref'),json_extract(p.value,'$.target_ref'),json_extract(p.value,'$.result_sha'),json_extract(p.value,'$.base_sha'),json_extract(p.value,'$.source_sha'),
 CASE WHEN source.repo_id=p.repo_id AND json_extract(source.summary,'$.commit_sha')=json_extract(p.value,'$.source_sha') THEN
 (SELECT julianday(json_extract(first.summary,'$.created_at')) FROM runs first INDEXED BY run_commit
 WHERE first.repo_id=p.repo_id AND json_extract(first.summary,'$.commit_sha')=json_extract(p.value,'$.source_sha')
 ORDER BY first.sequence LIMIT 1) END
 FROM p JOIN repositories r ON r.id=p.repo_id
 LEFT JOIN runs source ON source.id=json_extract(p.value,'$.source_run_id')
`, args...)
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

// Landing needs each exact promotion receipt, while releases use the existing
// delivered-tag index. Ordinary branch publications cannot prove either fact.
func deliveryPublications(ctx context.Context, tx *sql.Tx, repos []string, promotions map[string]*deliveryPromotion) (map[deliveryCommit]bool, error) {
	ids := make([]string, 0, len(promotions))
	for id := range promotions {
		ids = append(ids, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT (SELECT canonical FROM repositories WHERE id=publications.repo_id),json_extract(value,'$.promotion_id'),json_extract(value,'$.ref'),json_extract(value,'$.commit_sha'),json_extract(value,'$.object_sha')
 FROM publications WHERE status='delivered'
 AND repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?)))
 AND json_extract(value,'$.promotion_id') IN (SELECT value FROM json_each(?))`, encode(repos), encode(ids))
	if err != nil {
		return nil, databaseError(err)
	}
	for rows.Next() {
		var repo, id, ref, object string
		var commit sql.NullString
		if err = rows.Scan(&repo, &id, &ref, &commit, &object); err != nil {
			break
		}
		if p := promotions[id]; p != nil && p.repo == repo && p.target == ref && p.result == commit.String && p.result == object {
			p.landed = true
		}
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return nil, databaseError(err)
	}
	return deliveryReleases(ctx, tx, repos)
}

func deliveryReleases(ctx context.Context, tx *sql.Tx, repos []string) (map[deliveryCommit]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.canonical,json_extract(d.value,'$.release.commit_sha')
 FROM publications d INDEXED BY released_tag JOIN repositories r ON r.id=d.repo_id
 WHERE d.status='delivered' AND json_extract(d.value,'$.release') IS NOT NULL
 AND r.canonical IN (SELECT value FROM json_each(?))`, encode(repos))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	released := map[deliveryCommit]bool{}
	for rows.Next() {
		var c deliveryCommit
		if err = rows.Scan(&c.repo, &c.sha); err != nil {
			return nil, databaseError(err)
		}
		if c.sha != "" {
			released[c] = true
		}
	}
	return released, databaseError(rows.Err())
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
