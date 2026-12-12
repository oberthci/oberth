package store

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
)

// Read claim history as well as observed live claims: handoffs can retain a
// last worker without joining a live lease session. Migrated locks remain historical.
func (l *issueList) readViews(ctx context.Context, scope issueScope, facts []issueFact) error {
	members, err := queryLeaseMembers(ctx, l.tx, `issue_leases l JOIN issues ON issues.id=l.issue_id WHERE (`+scope.sql+`)`, scope.args)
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
	l.views = map[int64]string{}
	for _, v := range facts {
		status := v.workStatus
		if v.delivery == "landed" || v.delivery == "released" {
			status = v.delivery
		}
		var lock *model.IssueLock
		if held, ok := locks[v.id]; ok {
			lock = &held
		}
		l.views[v.id] = model.IssueView(model.IssueState(v.state), status, lock, l.now)
	}
	return nil
}

func (l issueList) viewSet(set string, args []any) (string, []any) {
	if l.views == nil {
		return `SELECT *,'' issue_view FROM (` + set + `)`, args
	}
	return `WITH views AS MATERIALIZED (SELECT cast(key AS INTEGER) id,value view FROM json_each(?)) SELECT i.*,v.view issue_view FROM (` + set + `) i JOIN views v ON v.id=i.id`, append([]any{encode(l.views)}, args...)
}

func (l *issueList) observeWorkspace(ctx context.Context, s *Store, scope issueScope, facts []issueFact) error {
	var err error
	l.work, err = s.issueWork(ctx, l.tx, scope, l.now)
	if err != nil {
		return err
	}
	if l.filter.View != "" {
		return l.readViews(ctx, scope, facts)
	}
	return nil
}
