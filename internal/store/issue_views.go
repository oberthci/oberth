package store

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
)

// Claims lead: each names one issue, so the read never walks the issues
// table, also after ANALYZE.
const leaseHistoryFrom = `issue_leases l CROSS JOIN issues ON issues.id=l.issue_id WHERE `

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
		_, running := l.running[v.id]
		l.views[v.id] = (model.Issue{State: model.IssueState(v.state), Priority: v.priority, Lock: lock, RunLive: running}).WorkspaceView(l.now)
	}
	return nil
}

func (l *issueList) observeWorkspace(ctx context.Context, s *Store, scope issueScope, facts []issueFact) error {
	var err error
	if search := newIssueSearch(l.filter, scope); search != nil {
		if err = search.readMatches(ctx, l.tx, facts); err != nil {
			return err
		}
		l.searchMatches = search.matches
	}
	l.facts = facts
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
