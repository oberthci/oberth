package store

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
)

// Claims lead: each names one issue, so the read never walks the issues
// table, also after ANALYZE.
const leaseHistoryFrom = `issue_leases l CROSS JOIN issues ON issues.id=l.issue_id WHERE issues.state='open' AND `

// Read claim history as well as observed live claims: handoffs can retain a
// last worker without joining a live lease session. Migrated locks remain historical.
func (l *issueList) readViews(ctx context.Context, scope issueScope, facts []issueFact) error {
	members, err := queryLeaseMembers(ctx, l.tx, leaseHistoryFrom+`(`+scope.sql+`)`, scope.args)
	if err != nil {
		return err
	}
	locks := map[int64]model.IssueLock{}
	for _, v := range members {
		locks[v.ID] = *v.Lock
	}
	for id, lock := range l.work {
		locks[id] = lock
	}
	l.facts = facts
	l.locks = locks
	l.views = map[int64]string{}
	for _, v := range facts {
		var lock *model.IssueLock
		if held, ok := locks[v.id]; ok {
			lock = &held
		}
		l.views[v.id] = (model.Issue{State: model.IssueState(v.state), WorkStatus: model.IssueWorkStatus(v.workStatus), Delivery: v.delivery, Lock: lock, RunLive: l.running[v.id]}).WorkspaceView(l.now)
	}
	return nil
}

func (l issueList) viewSet(set string, args []any) (string, []any) {
	observations := map[int64]map[string]string{}
	for id, view := range l.views {
		agent := ""
		if lock, ok := l.work[id]; ok && lock.Live(l.now) {
			agent = lock.Session().AgentKey()
		}
		observations[id] = map[string]string{"view": view, "agent": agent}
	}
	query := `WITH views AS MATERIALIZED (SELECT cast(key AS INTEGER) id,json_extract(value,'$.view') view,json_extract(value,'$.agent') agent FROM json_each(?)) SELECT i.id,i.value,i.state,i.priority,i.work_status,v.view='working' working,v.view issue_view,v.agent lease_agent FROM (` + set + `) i JOIN views v ON v.id=i.id`
	return query, append([]any{encode(observations)}, args...)
}

func (l *issueList) observeWorkspace(ctx context.Context, s *Store, scope issueScope, facts []issueFact) error {
	var err error
	l.facts = facts
	if err = l.readSearchMatches(ctx, scope); err != nil {
		return err
	}
	l.work, err = l.readWork(ctx, s, scope)
	if err != nil {
		return err
	}
	l.running, err = issueRunning(ctx, l.tx, scope, facts)
	if err != nil {
		return err
	}
	if ids := l.filter.MilestoneIDs(); len(ids) > 0 {
		l.parents = l.scopeMilestoneParents(ids)
	}
	return l.readViews(ctx, scope, facts)
}

func (l issueList) observedSet() (string, []any) {
	set, args := withIssueDelivery(l.set, l.args, l.delivery)
	return l.viewSet(set, args)
}

// Filters use the snapshot's existing facts and view rule. The rowid
// lookup fetches bodies only for the chosen page, without sorting authored JSON.
func (l issueList) pageIDs() ([]int64, bool) {
	if l.facts == nil || l.in == nil {
		return nil, false
	}
	ids := []int64{}
	for i := range l.facts {
		v := &l.facts[i]
		listed, known := l.lists(v, l.in)
		if !known {
			return nil, false
		}
		if listed && l.selects(v) {
			ids = append(ids, v.id)
		}
	}
	return ids, true
}

func (l issueList) pageBounds() (string, []any) {
	where, args := "1", []any{}
	if l.filter.Before > 0 {
		where += " AND id<?"
		args = append(args, l.filter.Before)
	}
	if l.filter.After > 0 {
		where += " AND id>?"
		args = append(args, l.filter.After)
	}
	return where, args
}
