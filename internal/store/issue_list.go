package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Issues lists the issues of canonical repositories (nil scope: all), newest
// first; an upstream's repository-less issues follow its repositories.
func (s *Store) Issues(ctx context.Context, scope []string, filter model.IssueFilter) ([]model.Issue, error) {
	page, err := s.issuePage(ctx, repositoryIssueScope(scope), filter)
	return page.Issues, err
}

// ScopedIssues lists an upstream scope's issues with the page's totals.
func (s *Store) ScopedIssues(ctx context.Context, scope stateport.IssueScope, filter model.IssueFilter) (stateport.IssuePage, error) {
	return s.issuePage(ctx, upstreamIssueScope(scope), filter)
}

// issueScope is a list scope as SQL and as the same rule over cached facts;
// without the rule, totals come from the scan.
type issueScope struct {
	sql  string
	args []any
	in   func(*issueFact) bool
}

func repositoryIssueScope(scope []string) issueScope {
	set := issueScope{in: func(*issueFact) bool { return true }}
	set.sql, set.args = scopePredicate("repo", scope)
	if scope != nil {
		upstreams := []string{}
		for _, repo := range scope {
			upstreams = append(upstreams, strings.SplitN(repo, "/", 2)[0])
		}
		p, a := scopePredicate("upstream", upstreams)
		set.sql = "(" + set.sql + " OR (repo='' AND " + p + "))"
		set.args = append(set.args, a...)
		set.in = func(v *issueFact) bool {
			return slices.Contains(scope, v.repo) || v.repo == "" && slices.Contains(upstreams, v.upstream)
		}
	}
	return set
}

func upstreamIssueScope(scope stateport.IssueScope) issueScope {
	set := issueScope{in: func(v *issueFact) bool {
		return scope.IncludesIssue(v.upstream, v.repo)
	}}
	set.sql, set.args = scopedIssuePredicate(scope)
	return set
}

// issueList is one list read: the issue set (scope, repository, kind and
// query) inside a read-only transaction, and the filter that pages it.
type issueList struct {
	parents       map[int64]bool
	searchMatches map[int64]bool
	facts         []issueFact
	views         map[int64]string
	locks         map[int64]model.IssueLock
	running       map[int64]bool
	work          map[int64]model.IssueLock
	delivery      map[int64]string
	tx            *sql.Tx
	set           string
	args          []any
	filter        model.IssueFilter
	in            func(*issueFact) bool
	now           time.Time
}

// issuePage reads the page and its totals in one snapshot, so a page's
// position always agrees with its counts. Scope applies before anything else.
func (s *Store) issuePage(ctx context.Context, scope issueScope, f model.IssueFilter) (stateport.IssuePage, error) {
	page := stateport.IssuePage{Issues: []model.Issue{}}
	if err := validateIssueFilter(f); err != nil {
		return page, err
	}
	if f.Label != "" {
		f.Label, _ = model.NormalizeIssueLabel(f.Label)
	}
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.options.Clock()
	list := issueList{tx: tx, filter: f, in: scope.in, now: now}
	list.set, list.args = issueSet(scope.sql, scope.args, f)
	facts, err := s.snapshotFacts(ctx, tx)
	if err != nil {
		return page, databaseError(err)
	}
	evidenceCtx, cancel := context.WithTimeout(ctx, s.options.IssueDeliveryBudget)
	facts, delivery, evidenceErr := s.snapshotDelivery(evidenceCtx, tx, facts, scope)
	cancel()
	page.DeliveryIncomplete = evidenceErr != nil
	if evidenceErr != nil && (f.WorkStatus == "merged" || f.WorkStatus == "released" || f.View == "merged") {
		problem := publicerr.New(publicerr.Unavailable, "delivery evidence incomplete", "Retry when delivery evidence is available.", nil)
		problem.Detail = "Next: issue_list with the same filters when evidence is available; omit work_status to read issues meanwhile."
		return page, problem
	}
	err = list.observeWorkspace(ctx, s, scope, facts)
	if err != nil {
		return page, err
	}
	page.LeaseAgents = model.IssueAgents(list.work, now)
	page.AgentClaims = list.agentClaims(facts)
	list.delivery = delivery
	if err = list.readPage(ctx, &page, facts); err != nil {
		return page, err
	}
	if f.Workspace {
		page.Workspace, err = list.workspace(ctx, scope, now, page.DeliveryIncomplete)
	}
	return page, err
}

func (list issueList) agentClaims(facts []issueFact) []stateport.AgentClaim {
	var claims []stateport.AgentClaim
	for id, lock := range list.work {
		if lock.SessionRef == "" || !lock.Live(list.now) {
			continue
		}
		if i, ok := slices.BinarySearchFunc(facts, id, func(f issueFact, id int64) int { return cmp.Compare(f.id, id) }); ok {
			claims = append(claims, stateport.AgentClaim{Issue: id, Upstream: facts[i].upstream, Repo: facts[i].repo, Lock: lock})
		}
	}
	return claims
}

const issueSearchText = `'#' || id || ' ' || json_extract(value,'$.title') || ' ' || coalesce(json_extract(value,'$.body'),'') || ' ' || coalesce(repo,'') || ' ' || coalesce((SELECT group_concat(value,' ') FROM json_each(issues.value,'$.labels')),'') || coalesce(' ' || nullif(json_extract(value,'$.short_title'),''),'')`

// issueSet selects the scope's issues matching the filter's repository, kind
// and query. Authored facts remain separate from the observed view.
func issueSet(scope string, args []any, f model.IssueFilter) (string, []any) {
	query := `SELECT id, value, state, priority, json_extract(value,'$.work_status') AS work_status,0 working FROM issues WHERE ` + scope
	args = append([]any{}, args...)
	if f.Priority != "" {
		query += ` AND priority IN (SELECT value FROM json_each(?))`
		args = append(args, encode(strings.Split(f.Priority, ",")))
	}
	if f.Repo != "" {
		query += ` AND repo=?`
		args = append(args, f.Repo)
	}
	if f.Kind != "" {
		query += ` AND json_extract(value,'$.kind')=?`
		args = append(args, string(f.Kind))
	} else {
		query += ` AND CASE WHEN json_valid(value) THEN json_extract(value,'$.kind') END IS NOT 'milestone'`
	}
	if f.Unassigned {
		query += ` AND NOT EXISTS(SELECT 1 FROM issue_milestones WHERE issue_id=issues.id)`
	}
	if f.Milestone > 0 {
		query += ` AND ` + milestoneChildren
		args = append(args, f.Milestone, f.Milestone)
	}

	if len(f.Milestones) > 0 {
		query += ` AND (`
		if slices.Contains(f.Milestones, int64(0)) {
			query += `NOT EXISTS(SELECT 1 FROM issue_milestones WHERE issue_id=issues.id) OR `
		}
		query += `EXISTS(SELECT 1 FROM issue_milestones m WHERE m.issue_id=issues.id AND (m.milestone_id IN (SELECT value FROM json_each(?) WHERE value>0) OR m.milestone_id IN (SELECT issue_id FROM issue_milestones WHERE milestone_id IN (SELECT value FROM json_each(?) WHERE value>0)))))`
		scopes := encode(f.Milestones)
		args = append(args, scopes, scopes)
	}
	if f.Label != "" {
		query += ` AND EXISTS (SELECT 1 FROM json_each(issues.value,'$.labels') WHERE value=?)`
		args = append(args, f.Label)
	}
	if f.Query != "" {
		query += ` AND oberth_contains_fold(?,` + issueSearchText + `)`
		args = append(args, f.Query)
	}
	return query, args
}

// selection applies state and derived view choices over the scoped set.
func (l issueList) selection() (string, []any) {
	where, args := "1", []any{}
	if l.filter.View != "" && l.filter.View != "all" {
		where += ` AND issue_view=?`
		args = append(args, l.filter.View)
	}
	if l.filter.State != "" && l.filter.State != "all" {
		where += ` AND state=?`
		args = append(args, l.filter.State)
	}
	if l.filter.WorkStatus != "" {
		if l.filter.WorkStatus == "released" {
			where += ` AND work_status='released' AND issue_view='merged'`
		} else {
			where += ` AND issue_view=?`
			args = append(args, string(l.filter.WorkStatus))
		}
	}
	if l.filter.Working {
		where += ` AND working`
	}
	return where, args
}

func (l issueList) pageQuery() (string, []any) {
	bounds, boundArgs := l.pageBounds()
	order := "DESC"
	if l.filter.After > 0 {
		order = "ASC"
	}
	if ids, indexed := l.pageIDs(); indexed {
		page := `SELECT id FROM issues WHERE id IN (SELECT value FROM json_each(?)) AND ` + bounds + ` ORDER BY id ` + order + ` LIMIT ?`
		query := `SELECT value FROM issues WHERE id IN (` + page + `) ORDER BY id ` + order
		return query, slices.Concat([]any{encode(ids)}, boundArgs, []any{l.filter.Limit})
	}
	where, args := l.selection()
	set, setArgs := l.observedSet()
	query := `SELECT value FROM (` + set + `) WHERE ` + where + ` AND (` + bounds + `) ORDER BY id ` + order + ` LIMIT ?`
	return query, slices.Concat(setArgs, args, boundArgs, []any{l.filter.Limit})
}

func (l issueList) rows(ctx context.Context) ([]model.Issue, error) {
	query, args := l.pageQuery()
	rows, err := l.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := []model.Issue{}
	for rows.Next() {
		var body string
		var v model.Issue
		if err := rows.Scan(&body); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			return nil, undecodable(issueRecord, err)
		}
		l.rowMemberships(&v)
		if err := l.readRowLease(ctx, &v); err != nil {
			return nil, err
		}
		v.RunLive = l.running[v.ID]
		v.View = l.views[v.ID]
		v.Delivery = l.delivery[v.ID]
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	if l.filter.After > 0 {
		slices.Reverse(out)
	}
	return out, nil
}

// totals is one aggregate pass over the set: the counts, the filter's total
// and how many of those are newer than the page. The set is materialized
// without bodies, so each issue's record is decoded once.
func (l issueList) totals(ctx context.Context, page *stateport.IssuePage) error {
	where, args := l.selection()
	set, setArgs := l.observedSet()
	query := `WITH listed AS MATERIALIZED (SELECT id,state,work_status,working,issue_view,priority FROM (` + set + `)) SELECT count(*) FILTER (WHERE ` + where + `),count(*) FILTER (WHERE ` + where + ` AND id>?)`
	dest := []any{&page.Total, &page.Offset}
	views := []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"}
	values := make([]int, len(views))
	for i, view := range views {
		query += `,count(*) FILTER (WHERE issue_view='` + view + `')`
		dest = append(dest, &values[i])
	}
	var released int
	query += `,count(*) FILTER (WHERE issue_view='merged' AND work_status='released')`
	dest = append(dest, &released)
	for _, value := range []struct {
		priority string
		dest     *int
	}{{"high", &page.Counts.High}, {"medium", &page.Counts.Medium}, {"low", &page.Counts.Low}} {
		query += `,count(*) FILTER (WHERE state='open' AND priority='` + value.priority + `')`
		dest = append(dest, value.dest)
	}
	err := l.tx.QueryRowContext(ctx, query+` FROM listed`, slices.Concat(setArgs, args, args, []any{newerThan(page.Issues, l.filter)})...).Scan(dest...)
	for i, view := range views {
		page.Counts.CountIssue(view, "", values[i])
	}
	page.Counts.Released = released
	return databaseError(err)
}

// newerThan is the ID above which an issue is newer than the page: its newest
// issue, or its cursor when the page is empty.
func newerThan(rows []model.Issue, f model.IssueFilter) int64 {
	switch {
	case len(rows) > 0:
		return rows[0].ID
	case f.Before > 0:
		return f.Before - 1
	default:
		return f.After
	}
}

func validateIssueFilter(filter model.IssueFilter) error {
	if err := filter.ValidatePriority(); err != nil {
		return err
	}
	if !validIssueFilterStatuses(filter) {
		return refuse(invalid, nil)
	}
	if filter.Limit < 1 || filter.Limit > 200 || !validIssuePaging(filter) {
		return refuse(invalid, nil)
	}
	if filter.Kind != "" && !filter.Kind.Valid() {
		return refuse(invalid, nil)
	}
	if filter.Label != "" {
		_, err := model.NormalizeIssueLabel(filter.Label)
		return err
	}
	return nil
}

// validIssuePaging allows one cursor at a time and no negative cursor.
func validIssuePaging(f model.IssueFilter) bool {
	return f.ValidMilestonePaging() && f.ValidMilestones() && f.Before >= 0 && f.After >= 0 && (f.Before == 0 || f.After == 0)
}

// The delivery projection feeds the shared counts and cursors.
func withIssueDelivery(set string, args []any, delivery map[int64]string) (string, []any) {
	query := `WITH delivery AS MATERIALIZED (SELECT cast(key AS INTEGER) id,value status FROM json_each(?))
 SELECT i.id,i.value,i.state,i.priority,coalesce(nullif(d.status,'none'),i.work_status) work_status,0 working
 FROM (` + set + `) i LEFT JOIN delivery d ON d.id=i.id`
	return query, append([]any{encode(delivery)}, args...)
}

func (l issueList) readPage(ctx context.Context, page *stateport.IssuePage, facts []issueFact) error {
	var err error
	if page.Issues, err = l.rows(ctx); err != nil {
		return err
	}
	cached := l.cachedTotals(page, facts)
	if !cached {
		if err = l.totals(ctx, page); err != nil {
			return err
		}
	}
	if l.filter.Workspace {
		if err = l.priorityCounts(&page.Counts); err != nil {
			return err
		}
	}
	page.Counts.DeliveryIncomplete = page.DeliveryIncomplete
	return l.finishPage(ctx, page, cached)
}

func (l issueList) finishPage(ctx context.Context, page *stateport.IssuePage, cached bool) error {
	if !page.DeliveryIncomplete {
		if page.Finished == nil {
			page.Finished = &model.IssueFinished{Count: page.Counts.Merged}
		}
		if !cached && page.Finished.Count > 0 {
			var oldest sql.NullString
			set, args := l.observedSet()
			err := l.tx.QueryRowContext(ctx, `SELECT min(json_extract(value,'$.updated_at')) FROM (`+set+`) WHERE state='open' AND work_status IN ('merged','released')`, args...).Scan(&oldest)
			if err != nil {
				return databaseError(err)
			}
			if oldest.Valid {
				at, e := time.Parse(time.RFC3339Nano, oldest.String)
				if e != nil {
					return undecodable(issueRecord, e)
				}
				page.Finished.OldestAt = &at
			}
		}
	}
	return nil
}

func validIssueFilterStatuses(f model.IssueFilter) bool {
	return model.ValidIssueView(f.View) && (f.WorkStatus == "" || f.WorkStatus.ValidFilter()) && (f.State == "" || f.State == "all" || model.IssueState(f.State).Valid())
}

// Closed rows retain the released decoder's ended claim/history shape.
func (l issueList) readRowLease(ctx context.Context, v *model.Issue) error {
	if v.State == model.IssueClosed {
		return readIssueLease(ctx, l.tx, v)
	}
	v.Lock, v.LastWorker = nil, nil
	if lock, ok := l.locks[v.ID]; ok {
		if lock.Live(l.now) {
			v.Lock = &lock
		} else {
			v.LastWorker = &lock
		}
	}
	return nil
}
