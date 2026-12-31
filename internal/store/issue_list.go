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
	running       map[int64]issueRun
	work          map[int64]model.IssueLock
	tx            *sql.Tx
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
		page.Workspace, err = list.workspace(ctx, scope, now, page.MilestoneCounts)
	}
	return page, err
}

func (list issueList) agentClaims(facts []issueFact) []stateport.AgentClaim {
	var claims []stateport.AgentClaim
	for id, lock := range list.work {
		if !lock.Live(list.now) {
			continue
		}
		if i, ok := slices.BinarySearchFunc(facts, id, func(f issueFact, id int64) int { return cmp.Compare(f.id, id) }); ok {
			claims = append(claims, stateport.AgentClaim{Issue: id, Upstream: facts[i].upstream, Repo: facts[i].repo, Lock: lock})
		}
	}
	return claims
}

func issueRowsQuery(ids []int64) (string, []any) {
	return `SELECT issues.value,leases.value,coalesce(leases.released,0) FROM json_each(?) AS page
 JOIN issues ON issues.id=page.value LEFT JOIN issue_leases leases ON leases.issue_id=issues.id ORDER BY page.key`, []any{encode(ids)}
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
		var lease sql.NullString
		var released bool
		if err := rows.Scan(&body, &lease, &released); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			return nil, undecodable(issueRecord, err)
		}
		l.rowMemberships(&v)
		if v.State == model.IssueClosed {
			if err := decodeIssueLease(&v, lease, released); err != nil {
				return nil, err
			}
		} else if err := l.readRowLease(ctx, &v); err != nil {
			return nil, err
		}
		run, live := l.running[v.ID]
		v.RunID, v.RunAgent, v.RunLive = run.id, run.actor, live
		v.View = l.views[v.ID]
		v.ObserveListWork()
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	if err := readPageClosers(ctx, l.tx, out); err != nil {
		return nil, err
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
	priority := l.filter.ForPriorityCounts()
	allOwners := l
	allOwners.filter.Owner = ""
	if counts != nil {
		counts.CountIssue(model.IssueViewOpen, 0)
		counts.CountSelectedPriority("", 0)
	}
	for i := range l.facts {
		v := &l.facts[i]
		listed, known := allOwners.lists(v, l.in)
		if !known {
			return nil, undecodable(issueRecord, nil)
		}
		if !listed {
			continue
		}
		if counts != nil && l.matchesSelection(v) {
			counts.CountOwner(v.owner)
		}
		if !l.filter.MatchesOwner(v.owner) {
			continue
		}
		view := l.views[v.id]
		if counts != nil {
			l.filter.CountListIssue(counts, view, v.priority)
			if priority.MatchesState(v.state) && priority.MatchesView(view) {
				counts.CountSelectedPriority(v.priority, 1)
			}
		}
		if !l.matchesSelection(v) {
			continue
		}
		keys = append(keys, l.orderKey(v, view))
	}
	slices.SortFunc(keys, l.filter.CompareListOrder)
	return keys, nil
}

func (l issueList) orderKey(v *issueFact, view string) model.IssueListOrder {
	key := model.IssueListOrder{ID: v.id, View: view, Priority: v.priority, Changed: v.changed, Closed: v.closed}
	if l.filter.View == model.IssueViewIdle {
		key.IdleSince = l.locks[v.id].WorkEndedAt()
	}
	return key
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
