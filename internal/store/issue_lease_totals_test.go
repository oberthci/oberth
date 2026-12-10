package store

import (
	"database/sql"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueLeaseDeliveredFactExpiry(t *testing.T) {
	s := testStore(t)
	start := s.options.Clock()
	now := start
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "delivered work", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, WorkStatus: new(model.IssueActive)})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"delivered", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	f := model.IssueFilter{State: "open", Limit: 50, Workspace: true, Windows: model.IssueWindows{Active: time.Minute}}
	for _, elapsed := range []time.Duration{30 * time.Minute, time.Hour + time.Nanosecond, 3*time.Hour + time.Nanosecond} {
		now = start.Add(elapsed)
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, f)
		requireOK(t, err)
		stale, working := 0, 0
		if elapsed > 3*time.Hour {
			stale = 1
		}
		if elapsed < time.Hour {
			working = 1
		}
		want := model.IssueCounts{Open: 1, Released: 1, Working: working, Stale: stale}
		wantWorkspace := want
		if working > 0 {
			wantWorkspace.AddAgent((model.IssueSession{Owner: a.Actor, Agent: a.Actor}).Key())
		}
		if page.Total != 1 || !reflect.DeepEqual(page.Counts, want) || !reflect.DeepEqual(page.Workspace.Counts, wantWorkspace) || page.Issues[0].Stale != (stale == 1) {
			t.Fatalf("delivered lease observation at %s: counts=%+v workspace=%+v rows=%+v", elapsed, page.Counts, page.Workspace.Counts, page.Issues)
		}
	}
}

// Compare the fact path with the SQL oracle in the same snapshot, including
// authored active issues whose displayed status has delivery evidence.
func TestIssueLeaseFactTotalsMatchScan(t *testing.T) {
	s := workspacePerformanceStore(t)
	// Retain each status, lease state, milestone and closed lane for the
	// filter matrix; the separate query-cost test retains all 2,240 issues.
	_, err := s.writer.ExecContext(t.Context(), `DELETE FROM issues WHERE id>3 AND id NOT BETWEEN 2036 AND 2047 AND id<2231`)
	requireOK(t, err)
	start := s.options.Clock()
	for _, elapsed := range []time.Duration{0, time.Hour, 3*time.Hour + time.Nanosecond} {
		now := start.Add(elapsed)
		s.options.Clock = func() time.Time { return now }
		for _, scope := range []issueScope{
			upstreamIssueScope(stateport.IssueScope{Upstreams: []string{"origin"}}),
			repositoryIssueScope([]string{"origin/team/repo"}),
			upstreamIssueScope(stateport.IssueScope{Upstreams: []string{}}),
		} {
			for _, f := range leaseTotalsFilters() {
				compareLeaseFactTotals(t, s, scope, f)
			}
		}
	}
}

func leaseTotalsFilters() []model.IssueFilter {
	filters := []model.IssueFilter{
		{State: "open"}, {State: "closed"}, {State: "all"},
		{Working: true}, {Working: true, Stale: true},
		{Stale: true}, {ExcludeStale: true},
		{Before: 2043}, {After: 2040}, {Before: 1}, {After: 2240},
		{Kind: model.IssueMilestone}, {Repo: "origin/team/repo"},
	}
	for _, status := range []model.IssueWorkStatus{"todo", "active", "waiting", "review", "landed", "released"} {
		filters = append(filters, model.IssueFilter{WorkStatus: status}, model.IssueFilter{WorkStatus: status, Working: true})
	}
	for i := range filters {
		filters[i].Limit = 3
		filters[i].Windows = model.IssueWindows{Active: 2 * time.Hour, General: 24 * time.Hour}
	}
	return filters
}

func compareLeaseFactTotals(t *testing.T, s *Store, scope issueScope, f model.IssueFilter) {
	t.Helper()
	now := s.options.Clock()
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	list := issueList{tx: tx, filter: f, in: scope.in, delivery: map[int64]string{2037: "landed", 2038: "released"}}
	list.set, list.args = issueSet(scope.sql, scope.args, f, now)
	facts, cut, ok := s.snapshotFacts(t.Context(), tx, list.args[:2])
	if !ok {
		t.Fatal("could not read authored facts")
	}
	facts = slices.Clone(facts)
	for i := range facts {
		facts[i].delivery = list.delivery[facts[i].id]
	}
	list.work, err = issueWork(t.Context(), tx, scope, now)
	requireOK(t, err)
	list.set, list.args = issueDeliverySet(scope, f, now, list.delivery)
	list.set, list.args = list.workSet(list.set, list.args, now)
	issues, err := list.rows(t.Context())
	requireOK(t, err)
	cached, scan := stateport.IssuePage{Issues: issues}, stateport.IssuePage{Issues: issues}
	if !list.cachedTotals(&cached, facts, cut, now) {
		t.Fatal("lease observations disabled fact totals")
	}
	requireOK(t, list.totals(t.Context(), &scan))
	requireOK(t, list.finishPage(t.Context(), &scan, false))
	requireOK(t, list.finishPage(t.Context(), &cached, true))
	if !reflect.DeepEqual(cached, scan) {
		t.Fatalf("lease totals differ at %s, scope=%s filter=%+v\ncached=%+v total=%d offset=%d finished=%+v\nscan=%+v total=%d offset=%d finished=%+v", now, scope.sql, f, cached.Counts, cached.Total, cached.Offset, cached.Finished, scan.Counts, scan.Total, scan.Offset, scan.Finished)
	}
}
