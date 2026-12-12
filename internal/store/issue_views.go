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
	l.locks = locks
	l.views = map[int64]string{}
	for _, v := range facts {
		status := v.workStatus
		if v.delivery == "merged" || v.delivery == "released" {
			status = v.delivery
		}
		var lock *model.IssueLock
		if held, ok := locks[v.id]; ok {
			lock = &held
		}
		l.views[v.id] = (model.Issue{State: model.IssueState(v.state), WorkStatus: model.IssueWorkStatus(status), Lock: lock, RunLive: l.running[v.id]}).WorkspaceView(l.now)
	}
	return nil
}

func (l issueList) viewSet(set string, args []any) (string, []any) {
	observations := map[int64]map[string]string{}
	for id, view := range l.views {
		agent := ""
		if lock, ok := l.work[id]; ok && lock.Live(l.now) {
			agent = lock.Session().Key()
		}
		observations[id] = map[string]string{"view": view, "agent": agent}
	}
	query := `WITH views AS MATERIALIZED (SELECT cast(key AS INTEGER) id,json_extract(value,'$.view') view,json_extract(value,'$.agent') agent FROM json_each(?)) SELECT i.id,i.value,i.state,i.work_status,v.view='working' working,v.view issue_view,v.agent lease_agent FROM (` + set + `) i JOIN views v ON v.id=i.id`
	return query, append([]any{encode(observations)}, args...)
}

func (l *issueList) observeWorkspace(ctx context.Context, s *Store, scope issueScope, facts []issueFact) error {
	var err error
	l.work, err = s.issueWork(ctx, l.tx, scope, l.now)
	if err != nil {
		return err
	}
	l.running, err = issueRunning(ctx, l.tx, scope, facts)
	if err != nil {
		return err
	}
	return l.readViews(ctx, scope, facts)
}
