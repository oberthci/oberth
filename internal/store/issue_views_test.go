package store

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueWorkspaceViewsPartitionAndScan(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock().UTC()
	want := map[string]int{"open": 0, "in-progress": 0, "idle": 0, "todo": 0, "backlog": 0, "closed": 0}
	for _, status := range []string{"medium", "backlog"} {
		for _, claim := range []string{"live", "ended", "expired", "recent", "never"} {
			for _, migrated := range []bool{false, true} {
				view := seedViewFixture(t, s, viewClaimFixture{status: status, claim: claim, migrated: migrated}, now)
				want[view]++
				if (model.IssueFilter{}).MatchesView(view) {
					want["open"]++
				}
			}
		}
	}
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	total := 0
	for _, view := range []string{"in-progress", "idle", "backlog"} {
		f := model.IssueFilter{View: view, State: "open", Limit: 200, Workspace: true}
		page, err := s.ScopedIssues(t.Context(), scope, f)
		requireOK(t, err)
		if page.Total != want[view] || len(page.Issues) != want[view] {
			t.Fatalf("%s total=%d want %d", view, page.Total, want[view])
		}
		if fmt.Sprint(page.Counts.Views) != fmt.Sprint(want) {
			t.Fatalf("views=%v want %v", page.Counts.Views, want)
		}
		if fmt.Sprint(page.Workspace.Counts.Views) != fmt.Sprint(want) {
			t.Fatalf("workspace=%v want %v", page.Workspace.Counts.Views, want)
		}

		compareViewTotals(t, s, upstreamIssueScope(scope), f)
		compareViewTotals(t, s, upstreamIssueScope(stateport.IssueScope{Upstreams: []string{}}), f)
		if view != "backlog" {
			total += page.Total
		}
	}
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "open", State: "open", Limit: 200})
	requireOK(t, err)
	if total+page.Counts.Views["todo"] != page.Counts.Open {
		t.Fatalf("partition=%d all=%d", total, page.Counts.Open)
	}
}

type viewClaimFixture struct {
	status, claim string
	migrated      bool
}

func seedViewFixture(t *testing.T, s *Store, f viewClaimFixture, now time.Time) string {
	t.Helper()
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: fmt.Sprint(f), Upstream: "origin", Priority: model.IssuePriority(f.status)})
	requireOK(t, err)
	lock := viewFixtureLock(f, now)
	if lock != nil {
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,?)`, issue.ID, encode(lock), lock.EndedAt != nil, !f.migrated && lock.EndedAt == nil)
		requireOK(t, err)
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET value=? WHERE id=?`, encode(issue.Content()), issue.ID)
	requireOK(t, err)
	return (model.Issue{State: issue.State, Priority: issue.Priority, Lock: lock}).WorkspaceView(now)
}

func viewFixtureLock(f viewClaimFixture, now time.Time) *model.IssueLock {
	if f.claim == "never" {
		return nil
	}
	end := now.Add(-3 * time.Hour)
	lock := &model.IssueLock{Agent: "worker", Owner: "operator", ExpiresAt: now.Add(time.Hour), Migrated: f.migrated}
	switch f.claim {
	case "ended":
		lock.EndedAt = &end
	case "expired":
		lock.ExpiresAt = end
	case "recent":
		at := now.Add(-time.Hour)
		lock.EndedAt = &at
	}
	if f.migrated {
		lock.EndedAt = &end
	}
	return lock
}

func compareViewTotals(t *testing.T, s *Store, scope issueScope, f model.IssueFilter) {
	t.Helper()
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	l := issueList{tx: tx, filter: f, in: scope.in, now: s.options.Clock()}
	l.set, l.args = issueSet(scope.sql, scope.args, f)
	facts, err := s.snapshotFacts(t.Context(), tx)
	if err != nil {
		t.Fatal("facts")
	}
	l.work, err = s.issueWork(t.Context(), tx, scope, l.now)
	requireOK(t, err)
	requireOK(t, l.readViews(t.Context(), scope, facts))
	cached, scan := stateport.IssuePage{}, stateport.IssuePage{}
	if !l.cachedTotals(&cached, facts) {
		t.Fatal("cache declined")
	}
	requireOK(t, l.totals(t.Context(), &scan))
	if fmt.Sprint(cached.Counts) != fmt.Sprint(scan.Counts) || cached.Total != scan.Total {
		t.Fatalf("cached=%+v/%d scan=%+v/%d", cached.Counts, cached.Total, scan.Counts, scan.Total)
	}
}

func TestIssueReleaseClosesAtomically(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	seedMalformedReleasedIssue(t, s, repo.Canonical)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "ship", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"release-close", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	closed, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if closed.State != model.IssueClosed || closed.ClosedAt == nil || closed.Revision != issue.Revision+1 {
		t.Fatalf("released issue remained open: %+v", closed)
	}
	rows, err := s.IssueActivity(t.Context(), stateport.IssueActivityQuery{All: true, Scope: stateport.IssueScope{Upstreams: []string{"origin"}}, IssueBranch: stateport.IssueBranch{IssueID: issue.ID}})
	requireOK(t, err)
	found := false
	for _, row := range rows {
		found = found || row.Status == "released" && row.Summary == "Released; issue closed"
	}
	if !found {
		t.Fatal("no durable closure activity", rows)
	}
}

func TestIssueReleaseRollbackAndStartup(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "atomic ship", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"atomic-release", "sha", stepmodel.RunPassed})
	p := model.Promotion{ID: "p-atomic", Repo: run.Repo, SourceRunID: run.ID, SourceRef: run.Ref, SourceSHA: *run.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "land-atomic", Repo: run.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	_, err = s.writer.ExecContext(t.Context(), `CREATE TRIGGER refuse_issue_release BEFORE INSERT ON events WHEN json_extract(NEW.value,'$.summary')='Released; issue closed' BEGIN SELECT RAISE(ABORT,'injected activity failure'); END`)
	requireOK(t, err)
	release := model.Publication{ID: "release-atomic", Repo: run.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}}
	head := independentHead(t, s.readers)
	err = s.change(t.Context(), mutation{"publisher", "publication.settle", "publication", release.ID, nil}, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `INSERT INTO publications(id,repo_id,status,value) VALUES(?,?,?,?)`, release.ID, repo.ID, release.Status, encode(release))
		return err
	})
	if err == nil {
		t.Fatal("release committed without activity")
	}
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.State != model.IssueOpen || got.Revision != issue.Revision || independentHead(t, s.readers) != head {
		t.Fatal("release rollback changed issue or audit", got)
	}
	_, err = s.writer.ExecContext(t.Context(), `DROP TRIGGER refuse_issue_release`)
	requireOK(t, err)
	seedIssuePublication(t, s, release)
	seedMalformedReleasedIssue(t, s, repo.Canonical)
	// Model an existing installation with recorded release evidence and an open issue.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET state='open',value=json_set(value,'$.state','open','$.closed_at',NULL) WHERE id=?`, issue.ID)
	requireOK(t, err)
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	got, err = fresh.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.State != model.IssueClosed {
		t.Fatal("existing released issue stayed open", got)
	}
	before := independentHead(t, fresh.readers)
	requireOK(t, fresh.reconcileReleasedIssues(t.Context()))
	if independentHead(t, fresh.readers) != before {
		t.Fatal("reconciliation writes after issues are closed")
	}
	now = now.Add(time.Hour)
	_, err = fresh.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "new work after release", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	writer, err := fresh.writer.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = writer.Rollback() }()
	readOnly, err := Open(t.Context(), fresh.path, fresh.options)
	requireOK(t, err)
	requireOK(t, readOnly.Close())
}

func TestIssueReleaseReceiptBeforePromotionCloses(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	seedMalformedReleasedIssue(t, s, repo.Canonical)
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "late evidence", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"late-release", "sha", stepmodel.RunPassed})
	p := model.Promotion{ID: "p-late", Repo: run.Repo, SourceRunID: run.ID, SourceRef: run.Ref, SourceSHA: *run.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePublication(t, s, model.Publication{ID: "release-late", Repo: run.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: p.ResultSHA}})
	seedIssuePublication(t, s, model.Publication{ID: "land-late", Repo: run.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	before, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if before.State != model.IssueOpen {
		t.Fatal("unproven release closed issue")
	}
	seedIssuePromotion(t, s, p)
	after, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if after.State != model.IssueClosed {
		t.Fatal("late promotion did not close released issue")
	}
}

func TestIssueExistingEndedClaimsRemainIdle(t *testing.T) {
	s := testStore(t)
	current := s.options.Clock().UTC()
	now := current.Add(-12 * time.Hour)
	s.options.Clock = func() time.Time { return now }
	a := stateport.Action{Actor: "operator"}
	old, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "migrated before this version", Upstream: "origin"})
	requireOK(t, err)
	native, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "native CLI without transport", Upstream: "origin"})
	requireOK(t, err)
	// Repeated five-minute renewals could retain an old acquisition for hours.
	end := current.Add(-3 * time.Hour)
	history := model.IssueLock{Owner: "old", Agent: "old", AcquiredAt: now, ExpiresAt: end, EndedAt: &end}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,1,1)`, old.ID, encode(history))
	requireOK(t, err)
	now = current.Add(-4 * time.Hour)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: native.ID, Owner: a.Actor}))
	now = end
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: native.ID, Owner: a.Actor, Release: true}))
	now = current
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	migrated, err := fresh.Issue(t.Context(), old.ID)
	requireOK(t, err)
	if migrated.LastWorker == nil || !migrated.LastWorker.Migrated || migrated.Revision != old.Revision || !migrated.UpdatedAt.Equal(old.UpdatedAt) {
		t.Fatal("existing migration was not marked without editing authored state", migrated)
	}
	page, err := fresh.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "idle", State: "open", Limit: 50})
	requireOK(t, err)
	if page.Total != 2 || page.Issues[0].ID != native.ID || page.Issues[1].ID != old.ID || page.Counts.Views["idle"] != 2 {
		t.Fatal("ended claim history did not stay Idle", page)
	}
}

func seedMalformedReleasedIssue(t *testing.T, s *Store, repo string) {
	t.Helper()
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issues(revision,upstream,repo,state,value) VALUES(1,'origin',?,'open','not-json')`, repo)
	requireOK(t, err)
}

func TestIssueLinkReleasedBranchClosesAtomically(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "link after release", Upstream: "origin", Repo: repo.Canonical})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"link-release", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	_, err = s.writer.ExecContext(t.Context(), `CREATE TRIGGER refuse_link_release BEFORE INSERT ON events WHEN json_extract(NEW.value,'$.summary')='Released; issue closed' BEGIN SELECT RAISE(ABORT,'injected activity failure'); END`)
	requireOK(t, err)
	patch := model.IssuePatch{ID: issue.ID, Branch: new("topic")}
	_, err = s.UpdateIssue(t.Context(), a, patch)
	if err == nil {
		t.Fatal("linked released branch without atomic closure activity")
	}
	unchanged, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if unchanged.Branch != "" || unchanged.State != model.IssueOpen {
		t.Fatal("failed link was not rolled back", unchanged)
	}
	_, err = s.writer.ExecContext(t.Context(), `DROP TRIGGER refuse_link_release`)
	requireOK(t, err)
	linked, err := s.UpdateIssue(t.Context(), a, patch)
	requireOK(t, err)
	saved, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if linked.State != model.IssueClosed || saved.State != model.IssueClosed {
		t.Fatal("released branch link stayed open", linked, saved)
	}
	q := importedBatch()
	q.Records = q.Records[:1]
	q.Records[0].Repo, q.Records[0].Branch, q.Records[0].Upstream = repo.Canonical, "refs/heads/topic", "origin"
	_, err = s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	imported, err := s.Issue(t.Context(), q.Records[0].ID)
	requireOK(t, err)
	if imported.State != model.IssueClosed {
		t.Fatal("imported released branch stayed open", imported)
	}
}

func TestIssueReleaseEndsClaimWithEvent(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "claimed release", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"claimed-release", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE kind='issue.released' AND json_extract(value,'$.issue_id')=?`, issue.ID).Scan(&count))
	if count != 1 {
		t.Fatal("auto-close did not emit exactly one normal lease release", count)
	}
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events e,json_each(e.value,'$.data') d WHERE e.kind='issue.released' AND json_extract(e.value,'$.issue_id')=? AND json_extract(d.value,'$.kind')='holder' AND json_extract(d.value,'$.summary')='Holder: none'`, issue.ID).Scan(&count))
	if count != 1 {
		t.Fatal("lease release lacks its normal holder activity", count)
	}
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.Lock != nil || got.LastWorker == nil || got.LastWorker.EndedAt == nil {
		t.Fatal("claim was not released", got)
	}
}

func TestIssueOpenReleasedMergedCounts(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	for _, status := range []string{"merged", "released", ""} {
		seedViewFixture(t, s, viewClaimFixture{status: status, claim: "never"}, now)
	}
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "merged", State: "open", Workspace: true, Limit: 200})
	requireOK(t, err)
	if page.Total != 2 || len(page.Issues) != 2 || page.Counts.Views["merged"] != 2 || page.Workspace.Counts.Views["merged"] != 2 {
		t.Fatalf("landed+released must be merged: %+v", page)
	}
}

func TestIssueExistingMigratedLeaseExcludedFromIdle(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock().UTC()
	s.options.Clock = func() time.Time { return now }
	a := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "current", Host: "node"}}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "reclaimed migrated issue", Upstream: "origin"})
	requireOK(t, err)
	end := now.Add(-3 * time.Hour)
	history := model.IssueLock{Owner: a.Actor, Agent: "old", AcquiredAt: end.Add(-time.Hour), ExpiresAt: end, EndedAt: &end}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,1,1)`, issue.ID, encode(history))
	requireOK(t, err)
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	before, err := fresh.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if before.LastWorker == nil || !before.LastWorker.Migrated || before.WorkspaceView(now) != "idle" {
		t.Fatal("ended migrated history must start Idle", before)
	}
	requireOK(t, fresh.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
	after, err := fresh.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if after.Lock == nil || after.Lock.Migrated || after.WorkspaceView(now) != "working" || after.Revision != issue.Revision || !after.UpdatedAt.Equal(issue.UpdatedAt) {
		t.Fatal("fresh claim must replace migrated history without editing authored facts", after)
	}
	page, err := fresh.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "idle", State: "open", Limit: 50})
	requireOK(t, err)
	if page.Total != 0 || page.Counts.Working != 1 || page.Counts.Idle != 0 {
		t.Fatal("reclaimed migrated issue must leave Idle immediately", page)
	}
}
