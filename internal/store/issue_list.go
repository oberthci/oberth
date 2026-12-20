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
	"github.com/oberthci/oberth/internal/stateport"
)

// Issues lists the issues of canonical repositories (nil scope: all), newest
// first; an upstream's repository-less issues follow its repositories.
func (s *Store) Issues(ctx context.Context, scope []string, filter model.IssueFilter) ([]model.Issue, error) {
	if filter.View == "" && filter.State == "" {
		filter.State = "all"
	}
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
	running       map[int64]string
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
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.options.Clock()
	list := issueList{tx: tx, filter: f, in: scope.in, now: now}
	facts, err := s.snapshotFacts(ctx, tx)
	if err != nil {
		return page, databaseError(err)
	}
	if search := newIssueSearch(f, scope); search != nil {
		if err := search.readMatches(ctx, tx, facts); err != nil {
			return page, err
		}
		list.searchMatches = search.matches
	}
	err = list.observeWorkspace(ctx, s, scope, facts)
	if err != nil {
		return page, err
	}
	page.LeaseAgents = model.IssueAgents(list.work, now)
	page.AgentClaims = list.agentClaims(facts)
	if err = list.readPage(ctx, &page, facts); err != nil {
		return page, err
	}
	if f.Workspace {
		page.Workspace, err = list.workspace(ctx, scope, now)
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

const issueSearchMetadata = `'#' || id || ' ' || coalesce(json_extract(value,'$.title'),'') || ' ' || repo || ' ' || coalesce(json_extract(value,'$.short_title'),'') || ' ' || coalesce((SELECT group_concat(value,' ') FROM json_each(issues.value,'$.labels')),'')`

// issueSet preselects word matches without narrowing the priority, view or
// milestones. Metadata can satisfy each word without copying the body.
func issueSet(scope string, args []any, f model.IssueFilter) (string, []any) {
	query := `SELECT id FROM issues WHERE ` + scope
	args = append([]any{}, args...)
	if f.Repo != "" {
		query += ` AND repo=?`
		args = append(args, f.Repo)
	}
	for _, word := range strings.Fields(f.Query) {
		query += ` AND CASE WHEN json_valid(value) THEN oberth_contains_fold(?,` + issueSearchMetadata + `) OR oberth_contains_fold(?,json_extract(value,'$.body')) END`
		args = append(args, word, word)
	}
	return query, args
}

func (l issueList) pageQuery() (string, []any) {
	keys, err := l.pageOrder(nil)
	if err != nil {
		return `SELECT value FROM issues WHERE 0`, nil
	}
	ids := orderIDs(keys)
	start, end := model.IssueListWindow(ids, l.filter)
	return issueRowsQuery(ids[start:end])
}

func issueRowsQuery(ids []int64) (string, []any) {
	return `SELECT issues.value FROM json_each(?) AS page JOIN issues ON issues.id=page.value ORDER BY page.key`, []any{encode(ids)}
}

func (l issueList) rows(ctx context.Context) ([]model.Issue, error) {
	keys, err := l.pageOrder(nil)
	if err != nil {
		return nil, err
	}
	ids := orderIDs(keys)
	start, end := model.IssueListWindow(ids, l.filter)
	return l.readRows(ctx, ids[start:end])
}

func (l issueList) readRows(ctx context.Context, ids []int64) ([]model.Issue, error) {
	query, args := issueRowsQuery(ids)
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
		v.RunAgent, v.RunLive = l.running[v.ID]
		v.View = l.views[v.ID]
		if err := readClosedBy(ctx, l.tx, &v); err != nil {
			return nil, err
		}
		v.ObserveListWork()
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	return out, nil
}

func orderIDs(keys []model.IssueListOrder) []int64 {
	ids := make([]int64, len(keys))
	for i, key := range keys {
		ids[i] = key.ID
	}
	return ids
}

func (l issueList) pageOrder(counts *model.IssueCounts) ([]model.IssueListOrder, error) {
	keys := []model.IssueListOrder{}
	if counts != nil {
		counts.CountIssue(model.IssueViewOpen, 0)
		counts.CountPriority("", "", 0)
	}
	for i := range l.facts {
		v := &l.facts[i]
		listed, known := l.lists(v, l.in)
		if !known {
			return nil, undecodable(issueRecord, nil)
		}
		if !listed {
			continue
		}
		view := l.views[v.id]
		if counts != nil {
			if l.filter.IncludesViewPriority(view, v.priority) {
				counts.CountIssue(view, 1)
			}
			if l.prioritySelects(v) {
				counts.CountPriority("", v.priority, 1)
			}
		}
		if !l.selects(v) || !l.filter.IncludesViewPriority(view, v.priority) {
			continue
		}
		keys = append(keys, model.IssueListOrder{ID: v.id, View: view, Priority: v.priority, Changed: v.changed, Closed: v.closed})
	}
	slices.SortFunc(keys, l.filter.CompareListOrder)
	return keys, nil
}

func (l issueList) totals(_ context.Context, page *stateport.IssuePage) error {
	keys, err := l.pageOrder(&page.Counts)
	if err != nil {
		return err
	}
	page.Total = len(keys)
	page.Offset, _ = model.IssueListWindow(orderIDs(keys), l.filter)
	return nil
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
	return nil
}

// validIssuePaging allows one cursor at a time and no negative cursor.
func validIssuePaging(f model.IssueFilter) bool {
	return f.ValidMilestonePaging() && f.ValidMilestones() && f.Before >= 0 && f.After >= 0 && (f.Before == 0 || f.After == 0)
}

func (l issueList) readPage(ctx context.Context, page *stateport.IssuePage, facts []issueFact) error {
	keys, err := l.pageOrder(&page.Counts)
	if err != nil {
		return err
	}
	ids := orderIDs(keys)
	start, end := model.IssueListWindow(ids, l.filter)
	page.Total, page.Offset = len(ids), start
	page.Issues, err = l.readRows(ctx, ids[start:end])
	if err == nil {
		page.MilestoneCounts, page.Suggestions, err = l.milestoneFacets(facts)
	}
	return err
}

func validIssueFilterStatuses(f model.IssueFilter) bool {
	return model.ValidIssueView(f.View) && (f.State == "" || f.State == "all" || model.IssueState(f.State).Valid())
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
