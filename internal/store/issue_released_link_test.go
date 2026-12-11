package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueExplicitLinkToEarlierRelease(t *testing.T) {
	for _, selector := range []string{"both", "branch", "repo", "unchanged"} {
		t.Run(selector, func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			run := deliveryRun(t, s, issueDeliveryRun{"earlier", "sha", stepmodel.RunPassed})
			deliverIssueRun(t, s, run)
			now = now.Add(time.Hour)
			a := stateport.Action{Actor: "operator"}
			v := model.Issue{Kind: model.IssueManual, Title: "new issue", Upstream: "origin"}
			patch := model.IssuePatch{Repo: new(run.Repo), Branch: new(run.Ref)}
			switch selector {
			case "branch":
				v.Repo, patch.Repo = run.Repo, nil
			case "repo":
				v.Branch, patch.Branch = run.Ref, nil
			case "unchanged":
				v.Repo, v.Branch = run.Repo, run.Ref
			}
			// A branch requires its repository at creation.
			if selector == "repo" {
				v.Repo = "origin/other/repo"
			}
			issue, err := s.CreateIssue(t.Context(), a, v)
			requireOK(t, err)
			if issue.State != model.IssueOpen {
				t.Fatal("creation closed issue", issue)
			}
			patch.ID = issue.ID
			patch.ExpectedRevision = &issue.Revision
			requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
			linked, err := s.UpdateIssue(t.Context(), a, patch)
			requireOK(t, err)
			if linked.State != model.IssueClosed || linked.ClosedAt == nil || linked.Lock != nil {
				t.Fatal("earlier release link stayed open or claimed", linked)
			}
			b := stateport.IssueBranch{IssueID: issue.ID, Repo: run.Repo, Ref: run.Ref}
			assertIssueDelivery(t, s, b, "released")
			raw, err := json.Marshal(linked)
			requireOK(t, err)
			if !strings.Contains(string(raw), `"released_in":"v-earlier"`) {
				t.Fatal("release association missing", string(raw))
			}
			assertEarlierReleaseActivity(t, s, issue.ID)
			linked, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &run.Repo, Branch: &run.Ref})
			requireOK(t, err)
			assertEarlierReleaseActivity(t, s, issue.ID)
			now = now.Add(time.Hour)
			move := model.IssuePatch{ID: issue.ID, Branch: new("other")}
			if selector == "repo" {
				move = model.IssuePatch{ID: issue.ID, Repo: new("origin/other/repo")}
			}
			checkExplicitLinkLifecycle(t, s, linked, move)
		})
	}
}

func TestIssueExplicitLinkNamesFirstContainingRelease(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	run := deliveryRun(t, s, issueDeliveryRun{"earlier", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	now = now.Add(time.Hour)
	seedIssuePublication(t, s, model.Publication{ID: "release-later", Repo: run.Repo, Status: model.PublicationDelivered, UpdatedAt: now, Release: &model.ReleaseReceipt{Tag: "v-later", CommitSHA: "result-" + run.ID}})
	now = now.Add(time.Hour)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "first release", Upstream: "origin"})
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
	linked, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &run.Repo, Branch: &run.Ref})
	requireOK(t, err)
	if linked.State != model.IssueClosed || linked.ReleasedIn != "v-earlier" {
		t.Fatalf("linked state=%s released_in=%q; want closed, v-earlier", linked.State, linked.ReleasedIn)
	}
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	stored, err := fresh.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if stored.ReleasedIn != linked.ReleasedIn {
		t.Fatal("first release association lost after reopening store", stored)
	}
	assertEarlierReleaseActivity(t, fresh, issue.ID)
}

func TestIssueExplicitLinkTimestampTiesSurviveRecovery(t *testing.T) {
	for _, stamps := range []string{"updated", "created", "missing"} {
		t.Run(stamps, func(t *testing.T) { checkExplicitLinkTimestampTies(t, stamps) })
	}
}

func checkExplicitLinkTimestampTies(t *testing.T, stamps string) {
	t.Helper()
	s := testStore(t)
	run := deliveryRun(t, s, issueDeliveryRun{"tied-releases", "sha", stepmodel.RunPassed})
	p := model.Promotion{ID: "p", Repo: run.Repo, SourceRunID: run.ID, SourceRef: run.Ref, SourceSHA: *run.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	for i, tag := range []string{"refs/tags/v1.10.0", "refs/tags/v1.9.0"} {
		d := model.Publication{ID: fmt.Sprint("release-", i), Repo: p.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: tag, CommitSHA: p.ResultSHA}}
		switch stamps {
		case "updated":
			d.CreatedAt, d.UpdatedAt = time.Unix(int64(i), 0), time.Unix(100, 0)
		case "created":
			d.CreatedAt = time.Unix(100, 0)
		}
		seedIssuePublication(t, s, d)
	}
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "tied releases", Upstream: "origin"})
	requireOK(t, err)
	linked, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &run.Repo, Branch: &run.Ref})
	requireOK(t, err)
	if linked.State != model.IssueClosed || linked.ReleasedIn != "refs/tags/v1.9.0" {
		t.Fatalf("linked state=%s released_in=%q; want closed, refs/tags/v1.9.0", linked.State, linked.ReleasedIn)
	}
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	stored, err := fresh.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if stored.ReleasedIn != linked.ReleasedIn {
		t.Fatal("first release association lost after reopening store", stored)
	}
	rows, err := fresh.IssueActivity(t.Context(), stateport.IssueActivityQuery{All: true, Scope: stateport.IssueScope{Global: true}, IssueBranch: stateport.IssueBranch{IssueID: issue.ID}})
	requireOK(t, err)
	closures := 0
	for _, row := range rows {
		if row.Summary == "Released; issue closed" {
			closures++
			if row.ReleaseTag != linked.ReleasedIn {
				t.Fatal("closure names a different release", row)
			}
		}
	}
	if closures != 1 {
		t.Fatal("closure count", closures)
	}
}

func checkExplicitLinkLifecycle(t *testing.T, s *Store, linked model.Issue, move model.IssuePatch) {
	t.Helper()
	b := stateport.IssueBranch{IssueID: linked.ID, Repo: linked.Repo, Ref: linked.Branch}
	a := stateport.Action{Actor: "operator"}
	// Both the issue facts and release association survive a fresh store.
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	assertIssueDelivery(t, fresh, b, "released")
	requireOK(t, fresh.ReopenIssue(t.Context(), a, stateport.IssueClose{ID: linked.ID, Revision: linked.Revision}))
	assertIssueDelivery(t, fresh, b, "none")
	reopened, err := fresh.Issue(t.Context(), linked.ID)
	requireOK(t, err)
	assertNoReleasedAssociation(t, reopened)
	edited, err := fresh.UpdateIssue(t.Context(), a, model.IssuePatch{ID: linked.ID, Title: new("ordinary edit")})
	requireOK(t, err)
	if edited.State != model.IssueOpen {
		t.Fatal("ordinary edit closed reopened issue")
	}
	requireOK(t, fresh.reconcileReleasedIssues(t.Context()))
	assertIssueDelivery(t, fresh, b, "none")
	relinked, err := fresh.UpdateIssue(t.Context(), a, model.IssuePatch{ID: linked.ID, Branch: &b.Ref})
	requireOK(t, err)
	if relinked.State != model.IssueClosed {
		t.Fatal("explicit relink did not close reopened issue")
	}
	changed, err := fresh.UpdateIssue(t.Context(), a, move)
	requireOK(t, err)
	b.Repo, b.Ref = changed.Repo, changed.Branch
	assertNoReleasedAssociation(t, changed)
	assertIssueDelivery(t, fresh, b, "none")
}

func assertNoReleasedAssociation(t *testing.T, issue model.Issue) {
	t.Helper()
	raw, err := json.Marshal(issue)
	requireOK(t, err)
	if strings.Contains(string(raw), `"released_in"`) {
		t.Fatal("stale release association", string(raw))
	}
}

func assertEarlierReleaseActivity(t *testing.T, s *Store, id int64) {
	t.Helper()
	rows, err := s.IssueActivity(t.Context(), stateport.IssueActivityQuery{All: true, Scope: stateport.IssueScope{Upstreams: []string{"origin"}}, IssueBranch: stateport.IssueBranch{IssueID: id}})
	requireOK(t, err)
	count := 0
	for _, row := range rows {
		if row.Summary == "Released; issue closed" {
			count++
			raw, err := json.Marshal(row)
			requireOK(t, err)
			if row.Actor != "system" || row.Status != "released" || !strings.Contains(string(raw), `"release_tag":"v-earlier"`) {
				t.Fatal("closure lacks system actor or release", row)
			}
		}
	}
	if count != 1 {
		t.Fatal("closure activity count", count)
	}
	var released int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM events WHERE kind='issue.released' AND json_extract(value,'$.issue_id')=?`, id).Scan(&released))
	if released != 1 {
		t.Fatal("lease release count", released)
	}
}

func TestIssueEarlierReleaseLinkRollback(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	run := deliveryRun(t, s, issueDeliveryRun{"rollback-earlier", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	now = now.Add(time.Hour)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "rollback", Upstream: "origin"})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `CREATE TRIGGER refuse_earlier_release BEFORE INSERT ON events WHEN json_extract(NEW.value,'$.summary')='Released; issue closed' BEGIN SELECT RAISE(ABORT,'injected activity failure'); END`)
	requireOK(t, err)
	head := independentHead(t, s.readers)
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &run.Repo, Branch: &run.Ref})
	if err == nil {
		t.Fatal("link committed without closure activity")
	}
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if encode(got) != encode(issue) || independentHead(t, s.readers) != head {
		t.Fatal("failed link changed issue or audit", got)
	}
}

func TestIssueEarlierReleaseCreationAndImportStayOpen(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	run := deliveryRun(t, s, issueDeliveryRun{"creation-earlier", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	now = now.Add(time.Hour)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "plain creation", Upstream: "origin", Repo: run.Repo, Branch: run.Ref})
	requireOK(t, err)
	edited, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Title: new("title only")})
	requireOK(t, err)
	if edited.State != model.IssueOpen {
		t.Fatal("plain edit closed issue")
	}
	q := importedBatch()
	q.Records = q.Records[:1]
	v := &q.Records[0]
	v.Repo, v.Branch, v.Upstream, v.CreatedAt, v.UpdatedAt = run.Repo, run.Ref, "origin", now, now
	_, err = s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	requireOK(t, s.reconcileReleasedIssues(t.Context()))
	for _, id := range []int64{issue.ID, v.ID} {
		got, err := s.Issue(t.Context(), id)
		requireOK(t, err)
		if got.State != model.IssueOpen {
			t.Fatal("old release closed unlinked issue", got)
		}
		assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: id, Repo: run.Repo, Ref: run.Ref}, "none")
	}
}

func TestIssueEarlierReleaseLinkBeyondActivityLimit(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	run := deliveryRun(t, s, issueDeliveryRun{"oldest-release", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	// More recent landings fill the activity projection. They must not erase the
	// delivered release association available to an explicit link.
	for i := 0; i < 55; i++ {
		now = now.Add(time.Second)
		id := fmt.Sprint(i)
		p := model.Promotion{ID: "p-new-" + id, Repo: run.Repo, SourceRef: run.Ref, TargetRef: "refs/heads/main", SourceSHA: *run.CommitSHA, ResultSHA: "new-" + id, Status: model.PromotionPassed}
		seedIssuePromotion(t, s, p)
		seedIssuePublication(t, s, model.Publication{ID: "pub-new-" + id, Repo: run.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered, UpdatedAt: now})
	}
	now = now.Add(time.Hour)
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "bounded history", Upstream: "origin"})
	requireOK(t, err)
	linked, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &run.Repo, Branch: &run.Ref})
	requireOK(t, err)
	raw, _ := json.Marshal(linked)
	if linked.State != model.IssueClosed || !strings.Contains(string(raw), `"released_in":"v-oldest-release"`) {
		t.Fatal("bounded history erased release", linked)
	}
}

func TestIssueEarlierReleaseDoesNotCoverNewBranchHead(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	old := deliveryRun(t, s, issueDeliveryRun{"released-head", "old", stepmodel.RunPassed})
	deliverIssueRun(t, s, old)
	now = now.Add(time.Hour)
	_ = deliveryRun(t, s, issueDeliveryRun{"unreleased-head", "new", stepmodel.RunPassed})
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "new head", Upstream: "origin"})
	requireOK(t, err)
	linked, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issue.ID, Repo: &old.Repo, Branch: &old.Ref})
	requireOK(t, err)
	if linked.State != model.IssueOpen {
		t.Fatal("old release closed a newer branch head", linked)
	}
}
