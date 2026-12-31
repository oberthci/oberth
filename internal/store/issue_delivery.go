package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"slices"
	"time"
)

type deliveryCommit struct{ repo, sha string }
type deliveryPromotion struct {
	batchUncertain                              bool
	repo, id, ref, target, result, base, source string
	created                                     sql.NullFloat64
	issues, mentioned                           []int64
	issueCommits                                map[int64][]string
	revertedCommits                             []string
}

// deliveryReceipt is one delivered publication that can prove a landing, a
// release or both: the landing of a promotion of its repository, by the ref
// and the commit it delivered when that is its object, or a release of repo.
type deliveryReceipt struct {
	promotion, ref, commit, repo, release string
	actor, tag                            string
	at                                    time.Time
}

// deliveryPromotions reads the passed promotions of repos; ids selects by key.
func deliveryPromotions(ctx context.Context, tx *sql.Tx, repos, ids []string) (map[string]*deliveryPromotion, error) {
	filter, args := "", []any{encode(repos)}
	if ids != nil {
		filter = " AND id IN (SELECT value FROM json_each(?))"
		args = append(args, encode(ids))
	}
	rows, err := tx.QueryContext(ctx, `WITH p AS MATERIALIZED (SELECT repo_id,id,jsonb(value) value FROM promotions WHERE status='passed' AND repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?)))`+filter+`) SELECT r.canonical,p.id,json_extract(p.value,'$.source_ref'),json_extract(p.value,'$.target_ref'),json_extract(p.value,'$.result_sha'),json_extract(p.value,'$.base_sha'),json_extract(p.value,'$.source_sha'),coalesce(json_extract(p.value,'$.issue_ids'),'[]'),coalesce(json_extract(p.value,'$.issue_commits'),'null'),coalesce(json_extract(p.value,'$.reverted_commits'),'[]'),coalesce(json_extract(p.value,'$.batch_uncertain'),0),coalesce(json_extract(p.value,'$.mentioned_issue_ids'),'[]'),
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
		var ids, basis, reverts, mentioned string
		if err = rows.Scan(&p.repo, &p.id, recordField[string]{promotionRecord, &p.ref}, recordField[string]{promotionRecord, &p.target},
			recordField[string]{promotionRecord, &p.result}, recordField[string]{promotionRecord, &p.base}, recordField[string]{promotionRecord, &p.source},
			&ids, &basis, &reverts, recordField[bool]{promotionRecord, &p.batchUncertain}, &mentioned, &p.created); err != nil {
			return nil, databaseError(err)
		}
		if err = json.Unmarshal([]byte(ids), &p.issues); err != nil {
			return nil, undecodable(promotionRecord, err)
		}
		if err = json.Unmarshal([]byte(mentioned), &p.mentioned); err != nil {
			return nil, undecodable(promotionRecord, err)
		}
		if err = json.Unmarshal([]byte(basis), &p.issueCommits); err != nil {
			return nil, undecodable(promotionRecord, err)
		}
		if err = json.Unmarshal([]byte(reverts), &p.revertedCommits); err != nil {
			return nil, undecodable(promotionRecord, err)
		}
		out[p.id] = p
	}
	return out, databaseError(rows.Err())
}

// deliveryReceipts reads the delivered promotion and release publications of
// repos; ids selects by key. Ordinary branch publications prove nothing. A
// publication that names a promotion its repository does not hold yet costs
// one field: it is returned in pending, by promotion, to be read when that
// promotion is written.
func deliveryReceipts(ctx context.Context, tx *sql.Tx, repos, ids []string) (map[string]deliveryReceipt, map[string][]string, error) {
	filter, index, args := "", " INDEXED BY released_tag", []any{encode(repos)}
	if ids != nil {
		filter, index = " AND d.id IN (SELECT value FROM json_each(?))", ""
		args = append(args, encode(ids))
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.id,coalesce(p.id,json_extract(d.value,'$.promotion_id')),p.id IS NOT NULL,
 CASE WHEN p.id IS NOT NULL THEN coalesce(json_extract(d.value,'$.ref'),'') ELSE '' END,
 CASE WHEN p.id IS NOT NULL AND json_extract(d.value,'$.commit_sha')=json_extract(d.value,'$.object_sha') THEN json_extract(d.value,'$.commit_sha') ELSE '' END,`+deliveryHistoryFields+`
 FROM publications d LEFT JOIN promotions p ON p.id=json_extract(d.value,'$.promotion_id') AND p.repo_id=d.repo_id
 WHERE d.status='delivered' AND coalesce(json_extract(d.value,'$.promotion_id'),'')!='' AND d.repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?)))`+filter, args...)
	out, pending, err := promotionReceiptRows(rows, err)
	if err != nil {
		return nil, nil, err
	}

	rows, err = tx.QueryContext(ctx, `SELECT d.id,(SELECT canonical FROM repositories WHERE id=d.repo_id),json_extract(d.value,'$.release.commit_sha'),`+deliveryHistoryFields+`
 FROM publications d`+index+` WHERE d.status='delivered' AND json_extract(d.value,'$.release') IS NOT NULL
 AND d.repo_id IN (SELECT id FROM repositories WHERE canonical IN (SELECT value FROM json_each(?)))`+filter, args...)
	return out, pending, releaseReceiptRows(rows, err, out)
}

func promotionReceiptRows(rows *sql.Rows, err error) (map[string]deliveryReceipt, map[string][]string, error) {
	out, pending := map[string]deliveryReceipt{}, map[string][]string{}
	err = deliveryRows(rows, err, func(rows *sql.Rows) error {
		var id string
		var promotion sql.NullString
		var known bool
		var v deliveryReceipt
		var stamp string
		if err := rows.Scan(&id, &promotion, &known, &v.ref, &v.commit, &stamp, &v.actor, &v.tag); err != nil || promotion.String == "" {
			return err
		}
		v.at, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return undecodable(publicationRecord, err)
		}
		if v.promotion = promotion.String; known {
			out[id] = v
		} else {
			pending[v.promotion] = append(pending[v.promotion], id)
		}
		return nil
	})
	return out, pending, err
}

func releaseReceiptRows(rows *sql.Rows, err error, out map[string]deliveryReceipt) error {
	err = deliveryRows(rows, err, func(rows *sql.Rows) error {
		var id, repo string
		var release sql.NullString
		var stamp, actor, tag string
		if err := rows.Scan(&id, &repo, &release, &stamp, &actor, &tag); err != nil || release.String == "" {
			return err
		}
		v := out[id]
		v.repo, v.release = repo, release.String
		v.at, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return undecodable(publicationRecord, err)
		}
		v.actor, v.tag = actor, tag
		out[id] = v
		return nil
	})
	return err
}

// deliveryRows scans and closes the rows of a query.
func deliveryRows(rows *sql.Rows, err error, scan func(*sql.Rows) error) error {
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err = scan(rows); err != nil {
			return databaseError(err)
		}
	}
	return databaseError(rows.Err())
}

const issueDeliveryBudget = 250 * time.Millisecond

type deliveryDate struct {
	releasedSHA                 string
	landed, released, mentioned float64
	anyLanded, anyReleased      bool
	landings                    []deliveryLanding
}

type deliveryLanding struct {
	source float64
	at     time.Time
}

// deliveryDates keeps the newest source times for delivery status and the
// qualifying receipt times for claim ends.
func deliveryDates(promotions map[string]*deliveryPromotion, receipts map[string]deliveryReceipt) map[string]map[string]deliveryDate {
	landed, released := deliveryRoots(promotions, receipts)
	releaseAncestors(promotions, released)
	batchReleased := releasedBatchIssues(promotions, receipts)
	newest := map[string]map[string]deliveryDate{}
	for _, p := range promotions {
		at, ok := landed[p.id]
		if !ok {
			continue
		}
		if newest[p.repo] == nil {
			newest[p.repo] = map[string]deliveryDate{}
		}
		refs := model.PromotionDeliveryRefs(p.ref, p.issues)
		for _, ref := range refs {
			d := newest[p.repo][ref]
			d.anyLanded = true
			d.landed = max(d.landed, p.created.Float64)
			if p.created.Valid && !at.IsZero() {
				d.landings = append(d.landings, deliveryLanding{source: p.created.Float64, at: at})
			}
			if p.releasedRef(ref, released, batchReleased) {
				d.recordRelease(p)
			}
			newest[p.repo][ref] = d
		}
		for _, id := range p.mentioned {
			key := model.IssueDeliveryKey(id)
			d := newest[p.repo][key]
			d.mentioned = max(d.mentioned, p.created.Float64)
			newest[p.repo][key] = d
		}
	}
	return newest
}

func (d *deliveryDate) recordRelease(p *deliveryPromotion) {
	d.anyReleased = true
	if p.created.Float64 > d.released || p.created.Float64 == d.released && p.source > d.releasedSHA {
		d.released, d.releasedSHA = p.created.Float64, p.source
	}
}

func firstLandingAfter(floor float64, branch, batch deliveryDate) time.Time {
	var first time.Time
	for _, dates := range []deliveryDate{branch, batch} {
		for _, landing := range dates.landings {
			if landing.source > floor && (first.IsZero() || landing.at.Before(first)) {
				first = landing.at
			}
		}
	}
	return first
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
		return "merged"
	}
	return "none"
}

func releasedBatchIssues(promotions map[string]*deliveryPromotion, receipts map[string]deliveryReceipt) map[string][]string {
	hasBatch := false
	for _, p := range promotions {
		if len(p.issues) > 0 {
			hasBatch = true
			break
		}
	}
	if !hasBatch {
		return nil
	}
	records := make([]model.Promotion, 0, len(promotions))
	for _, p := range promotions {
		records = append(records, p.record())
	}
	releases := map[string][]string{}
	for _, receipt := range receipts {
		if receipt.release != "" {
			releases[receipt.repo] = append(releases[receipt.repo], receipt.release)
		}
	}
	out := map[string][]string{}
	for id, issues := range model.ReleasedPromotionIssues(records, releases) {
		for _, issue := range issues {
			out[id] = append(out[id], model.IssueDeliveryKey(issue))
		}
	}
	return out
}

func (p *deliveryPromotion) record() model.Promotion {
	return model.Promotion{IssueIDs: p.issues, IssueCommits: p.issueCommits, RevertedCommits: p.revertedCommits, BatchUncertain: p.batchUncertain, ID: p.id, Repo: p.repo, SourceRef: p.ref, TargetRef: p.target, ResultSHA: p.result, BaseSHA: p.base, SourceSHA: p.source, Status: model.PromotionPassed}
}

func deliveryRoots(promotions map[string]*deliveryPromotion, receipts map[string]deliveryReceipt) (map[string]time.Time, map[deliveryCommit]bool) {
	landed, released := map[string]time.Time{}, map[deliveryCommit]bool{}
	for _, v := range receipts {
		if v.release != "" {
			released[deliveryCommit{v.repo, v.release}] = true
		}
		if p := promotions[v.promotion]; p != nil && v.commit != "" && p.target == v.ref && p.result == v.commit {
			if first := landed[p.id]; first.IsZero() || !v.at.IsZero() && v.at.Before(first) {
				landed[p.id] = v.at
			}
		}
	}
	return landed, released
}

func (p *deliveryPromotion) releasedRef(ref string, released map[deliveryCommit]bool, batch map[string][]string) bool {
	return released[deliveryCommit{p.repo, p.result}] && (ref == p.ref || slices.Contains(batch[p.id], ref))
}
