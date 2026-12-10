package store

import (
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
		global := v.upstream == "" || v.upstream == "global"
		return !global && (scope.Upstreams == nil || slices.Contains(scope.Upstreams, v.upstream) || v.repo != "" && slices.Contains(scope.Upstreams, v.repo)) || scope.Global && global
	}}
	set.sql, set.args = scopedIssuePredicate(scope)
	return set
}

// issueList is one list read: the issue set (scope, repository, kind and
// query) inside a read-only transaction, and the filter that pages it.
type issueList struct {
	views    map[int64]string
	work     map[int64]model.IssueLock
	delivery map[int64]string
	tx       *sql.Tx
	set      string
	args     []any
	filter   model.IssueFilter
	in       func(*issueFact) bool
	now      time.Time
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
	list.set, list.args = issueSet(scope.sql, scope.args, f, now)
	facts, cut, cached := s.snapshotFacts(ctx, tx, list.args[:2])
	if !cached {
		return page, refuse(corrupt, nil)
	}
	evidenceCtx, cancel := context.WithTimeout(ctx, issueDeliveryBudget)
	facts, delivery, evidenceErr := s.snapshotDelivery(evidenceCtx, tx, facts, scope)
	cancel()
	page.DeliveryIncomplete = evidenceErr != nil
	if evidenceErr != nil && (f.WorkStatus == "landed" || f.WorkStatus == "released") {
		problem := publicerr.New(publicerr.Unavailable, "delivery evidence incomplete", "Retry when delivery evidence is available.", nil)
		problem.Detail = "Next: issue_list with the same filters when evidence is available; omit work_status to read issues meanwhile."
		return page, problem
	}
	err = list.observeWorkspace(ctx, scope, facts)
	if err != nil {
		return page, err
	}
	page.LeaseAgents = liveLeaseAgents(list.work, now)
	list.delivery = delivery
	list.set, list.args = issueDeliverySet(scope, f, now, delivery)
	list.set, list.args = list.workSet(list.set, list.args, now)
	if err = list.readPage(ctx, &page, facts, cut); err != nil {
		return page, err
	}
	if f.Workspace {
		page.Workspace, err = list.workspace(ctx, scope, now, page.DeliveryIncomplete)
	}
	return page, err
}

// issueSet selects the scope's issues matching the filter's repository, kind
// and query, with each one's work status and stale observation: the rule of
// model.IssueWindows.Stale, compared at the database's millisecond precision.
func issueSet(scope string, args []any, f model.IssueFilter, now time.Time) (string, []any) {
	query := `SELECT id, value, state, json_extract(value,'$.work_status') AS work_status,` +
		` coalesce(state='open' AND julianday(json_extract(value,'$.updated_at'))<=julianday(CASE json_extract(value,'$.work_status') WHEN 'active' THEN ? ELSE ? END),0) AS stale,0 working` +
		` FROM issues WHERE ` + scope
	args = append([]any{staleCutoff(now, f.Windows.Active), staleCutoff(now, f.Windows.General)}, args...)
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
		query += ` AND json_extract(value,'$.milestone') IS NULL`
	}
	if f.Milestone > 0 {
		query += ` AND ` + milestoneChildren
		args = append(args, f.Milestone, f.Milestone)
	}
	if f.Label != "" {
		query += ` AND EXISTS (SELECT 1 FROM json_each(issues.value,'$.labels') WHERE value=?)`
		args = append(args, f.Label)
	}
	if f.Query != "" {
		query += ` AND instr(lower(json_extract(value,'$.title') || ' ' || json_extract(value,'$.body')),lower(?))>0`
		args = append(args, f.Query)
	}
	return query, args
}

// staleCutoff is the latest update time that is stale at now; a zero window has none.
func staleCutoff(now time.Time, window time.Duration) any {
	if window <= 0 {
		return nil
	}
	return now.Add(-window).UTC().Format(time.RFC3339Nano)
}

// selection is the filter's state, work status and stale choice over the set.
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
		where += ` AND work_status=?`
		args = append(args, string(l.filter.WorkStatus))
	}
	if l.filter.Working {
		where += ` AND working`
	}
	if l.filter.Stale {
		where += ` AND stale`
	}
	if l.filter.ExcludeStale {
		where += ` AND NOT stale`
	}
	return where, args
}

func (l issueList) rows(ctx context.Context) ([]model.Issue, error) {
	where, args := l.selection()
	order := "DESC"
	if l.filter.Before > 0 {
		where += ` AND id<?`
		args = append(args, l.filter.Before)
	}
	if l.filter.After > 0 {
		where += ` AND id>?`
		args = append(args, l.filter.After)
		order = "ASC"
	}
	query := `SELECT value, stale, work_status FROM (` + l.set + `) WHERE ` + where + ` ORDER BY id ` + order + ` LIMIT ?`
	rows, err := l.tx.QueryContext(ctx, query, slices.Concat(l.args, args, []any{l.filter.Limit})...)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := []model.Issue{}
	for rows.Next() {
		var body string
		var stale bool
		var status any
		var v model.Issue
		if err := rows.Scan(&body, &stale, &status); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			return nil, refuse(corrupt, err)
		}
		if err := readIssueLease(ctx, l.tx, &v); err != nil {
			return nil, err
		}
		if lock, ok := l.work[v.ID]; ok && v.Lock != nil {
			v.Lock = &lock
		}
		v.View = l.views[v.ID]
		v.Stale = stale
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
	viewColumn := "'' issue_view"
	if l.views != nil {
		viewColumn = "issue_view"
	}
	query := `WITH listed AS MATERIALIZED (SELECT id, state, work_status, stale, working, ` + viewColumn + ` FROM (` + l.set + `))` +
		` SELECT count(*) FILTER (WHERE state='open'), count(*) FILTER (WHERE state='closed'),` +
		` count(*) FILTER (WHERE state='open' AND work_status='todo'), count(*) FILTER (WHERE state='open' AND work_status='active'),` +
		` count(*) FILTER (WHERE state='open' AND work_status='waiting'), count(*) FILTER (WHERE state='open' AND work_status='review'),` +
		` count(*) FILTER (WHERE state='open' AND work_status='landed'), count(*) FILTER (WHERE state='open' AND work_status='released'),` +
		` count(*) FILTER (WHERE working), count(*) FILTER (WHERE stale), count(*) FILTER (WHERE stale AND work_status='active'), count(*) FILTER (WHERE ` + where + `), count(*) FILTER (WHERE ` + where + ` AND id>?)`
	c := &page.Counts
	dest := []any{&c.Open, &c.Closed, &c.Todo, &c.Active, &c.Waiting, &c.Review, &c.Landed, &c.Released, &c.Working, &c.Stale, &c.StaleActive, &page.Total, &page.Offset}
	views := []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"}
	values := make([]int, len(views))
	if l.views != nil {
		for i, view := range views {
			query += `, count(*) FILTER (WHERE issue_view='` + view + `')`
			dest = append(dest, &values[i])
		}
	}
	err := l.tx.QueryRowContext(ctx, query+` FROM listed`, slices.Concat(l.args, args, args, []any{newerThan(page.Issues, l.filter)})...).Scan(dest...)
	if l.views != nil {
		for i, view := range views {
			c.CountView(view, values[i])
		}
	}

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

// validIssuePaging allows one cursor at a time and no negative cursor or window.
func validIssuePaging(f model.IssueFilter) bool {
	return f.Milestone >= 0 && f.Before >= 0 && f.After >= 0 && (f.Before == 0 || f.After == 0) && f.Windows.General >= 0 && f.Windows.Active >= 0
}

// The status projection feeds the existing counts, cursors and stale rule.
func issueDeliverySet(scope issueScope, f model.IssueFilter, now time.Time, delivery map[int64]string) (string, []any) {
	set, args := issueSet(scope.sql, scope.args, f, now)
	query := `WITH delivery AS MATERIALIZED (SELECT cast(key AS INTEGER) id,value status FROM json_each(?))
 SELECT id,value,state,work_status,coalesce(state='open' AND julianday(json_extract(value,'$.updated_at'))<=julianday(CASE WHEN work_status IN ('active','landed','released') THEN ? ELSE ? END),0) stale,0 working FROM (
 SELECT i.id,i.value,i.state,coalesce(nullif(d.status,'none'),i.work_status) work_status
 FROM (` + set + `) i LEFT JOIN delivery d ON d.id=i.id)`
	return query, append([]any{encode(delivery), staleCutoff(now, f.Windows.Active), staleCutoff(now, f.Windows.General)}, args...)
}

func (l issueList) readPage(ctx context.Context, page *stateport.IssuePage, facts []issueFact, cut [2]sql.NullFloat64) error {
	f := l.filter
	var err error
	if page.Issues, err = l.rows(ctx); err != nil {
		return err
	}
	cached := f.Query == "" && f.Milestone == 0 && f.Label == "" && !f.Unassigned
	cached = cached && l.cachedTotals(page, facts, cut, l.now)
	if !cached {
		if err = l.totals(ctx, page); err != nil {
			return err
		}
	}
	page.Counts.DeliveryIncomplete = page.DeliveryIncomplete
	return l.finishPage(ctx, page, cached)
}

func (l issueList) finishPage(ctx context.Context, page *stateport.IssuePage, cached bool) error {
	if !page.DeliveryIncomplete {
		if page.Finished == nil {
			page.Finished = &model.IssueFinished{Count: page.Counts.Landed + page.Counts.Released}
		}
		if !cached && page.Finished.Count > 0 {
			var oldest sql.NullString
			err := l.tx.QueryRowContext(ctx, `SELECT min(json_extract(value,'$.updated_at')) FROM (`+l.set+`) WHERE state='open' AND work_status IN ('landed','released')`, l.args...).Scan(&oldest)
			if err != nil {
				return databaseError(err)
			}
			if oldest.Valid {
				at, e := time.Parse(time.RFC3339Nano, oldest.String)
				if e != nil {
					return refuse(corrupt, e)
				}
				page.Finished.OldestAt = &at
			}
		}
	}
	return nil
}

func liveLeaseAgents(work map[int64]model.IssueLock, now time.Time) map[string]string {
	out := map[string]string{}
	for _, lock := range work {
		if lock.Live(now) {
			out[lock.Session().Key()] = lock.Vendor
		}
	}
	return out
}

func validIssueFilterStatuses(f model.IssueFilter) bool {
	return model.ValidIssueView(f.View) && (f.WorkStatus == "" || f.WorkStatus.ValidFilter()) && (f.State == "" || f.State == "all" || model.IssueState(f.State).Valid())
}
