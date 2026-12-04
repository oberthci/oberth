package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type issueDeliveryRun struct {
	id, sha string
	status  stepmodel.RunStatus
}

func deliveryRun(t *testing.T, s *Store, input issueDeliveryRun) stateport.Run {
	t.Helper()
	id, sha, status := input.id, input.sha, input.status
	r, _ := accepted(t, s, id)
	r.CommitSHA, r.ObjectSHA, r.Ref = new(sha), sha, "refs/heads/topic"
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,summary=? WHERE id=?`, r.Ref, encode(r.RunSummary), r.ID)
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "observer"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
	return r
}

func deliverIssueRun(t *testing.T, s *Store, r stateport.Run) {
	t.Helper()
	p := model.Promotion{ID: "p-" + r.ID, Repo: r.Repo, SourceRunID: r.ID, SourceRef: r.Ref, SourceSHA: *r.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result-" + r.ID, Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "pub-" + r.ID, Repo: r.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	seedIssuePublication(t, s, model.Publication{ID: "release-" + r.ID, Repo: r.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v-" + r.ID, CommitSHA: p.ResultSHA}})
}

func assertIssueDelivery(t *testing.T, s *Store, b stateport.IssueBranch, want string) {
	t.Helper()
	got, err := s.IssueDeliveries(t.Context(), []stateport.IssueBranch{b})
	requireOK(t, err)
	if got[b] != want {
		t.Fatalf("delivery = %q; want %q", got[b], want)
	}
}

func TestIssueDeliveryCIFloorOnBranchReuse(t *testing.T) {
	s := testStore(t)
	observer := stateport.Action{Actor: "observer"}
	first := deliveryRun(t, s, issueDeliveryRun{"first-failure", "broken", stepmodel.RunFailed})
	requireOK(t, s.ProjectCI(t.Context(), observer, first.ID))
	issues, err := s.Issues(t.Context(), nil, model.IssueFilter{Limit: 200})
	requireOK(t, err)
	b := stateport.IssueBranch{Repo: first.Repo, Ref: first.Ref, IssueID: issues[0].ID}
	a := deliveryRun(t, s, issueDeliveryRun{"commit-a", "a", stepmodel.RunPassed})
	requireOK(t, s.ProjectCI(t.Context(), observer, a.ID))
	deliverIssueRun(t, s, a)
	assertIssueDelivery(t, s, b, "released")
	// The same native issue reopens for B; A's delivered promotion/release is old.
	failed := deliveryRun(t, s, issueDeliveryRun{"commit-b", "b", stepmodel.RunFailed})
	requireOK(t, s.ProjectCI(t.Context(), observer, failed.ID))
	seedIssuePromotion(t, s, model.Promotion{ID: "failed-b", Repo: b.Repo, SourceRef: b.Ref, SourceRunID: failed.ID, SourceSHA: "b", Status: model.PromotionFailed})
	assertIssueDelivery(t, s, b, "none")
	// A later rerun of the floor's exact commit still cannot prove newer code.
	retry := deliveryRun(t, s, issueDeliveryRun{"retry-b", "b", stepmodel.RunPassed})
	deliverIssueRun(t, s, retry)
	assertIssueDelivery(t, s, b, "none")
	oldRetry := deliveryRun(t, s, issueDeliveryRun{"retry-a", "a", stepmodel.RunPassed})
	deliverIssueRun(t, s, oldRetry)
	assertIssueDelivery(t, s, b, "none")
	fixed := deliveryRun(t, s, issueDeliveryRun{"commit-c", "c", stepmodel.RunPassed})
	deliverIssueRun(t, s, fixed)
	assertIssueDelivery(t, s, b, "released")
	// Further failures while open and ordinary edits do not move the opening floor.
	again := deliveryRun(t, s, issueDeliveryRun{"still-open", "d", stepmodel.RunFailed})
	requireOK(t, s.ProjectCI(t.Context(), observer, again.ID))
	_, err = s.UpdateIssue(t.Context(), observer, model.IssuePatch{ID: b.IssueID, Title: new("edited")})
	requireOK(t, err)
	assertIssueDelivery(t, s, b, "released")
	// An operator can close a CI issue without a passing run. Its next failure
	// must establish a new floor too, rather than reuse the receipt verdict.
	current, err := s.Issue(t.Context(), b.IssueID)
	requireOK(t, err)
	requireOK(t, s.CloseIssue(t.Context(), observer, stateport.IssueClose{ID: current.ID, Revision: current.Revision, WorkID: current.CIWorkID}))
	next := deliveryRun(t, s, issueDeliveryRun{"after-manual-close", "e", stepmodel.RunFailed})
	requireOK(t, s.ProjectCI(t.Context(), observer, next.ID))
	assertIssueDelivery(t, s, b, "none")
}

func TestIssueDeliveryManualCreationAndReopenFloors(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	old := deliveryRun(t, s, issueDeliveryRun{"before-issue", "old", stepmodel.RunPassed})
	now = now.Add(time.Hour)
	action := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "repair", Upstream: "origin", Repo: old.Repo, Branch: old.Ref})
	requireOK(t, err)
	b := stateport.IssueBranch{Repo: old.Repo, Ref: old.Ref, IssueID: issue.ID}
	deliverIssueRun(t, s, old) // Publication after creation does not make old code new.
	assertIssueDelivery(t, s, b, "none")
	now = now.Add(time.Hour)
	fresh := deliveryRun(t, s, issueDeliveryRun{"after-issue", "fresh", stepmodel.RunPassed})
	deliverIssueRun(t, s, fresh)
	assertIssueDelivery(t, s, b, "released")
	now = now.Add(time.Hour)
	requireOK(t, s.CloseIssue(t.Context(), action, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
	assertIssueDelivery(t, s, b, "released")
	closed, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	requireOK(t, s.ReopenIssue(t.Context(), action, stateport.IssueClose{ID: issue.ID, Revision: closed.Revision}))
	assertIssueDelivery(t, s, b, "none")
	now = now.Add(time.Hour)
	latest := deliveryRun(t, s, issueDeliveryRun{"after-reopen", "latest", stepmodel.RunPassed})
	deliverIssueRun(t, s, latest)
	assertIssueDelivery(t, s, b, "released")
	// Two manual issues on one branch retain different floors within one batch.
	newer, err := s.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "new work", Upstream: "origin", Repo: old.Repo, Branch: old.Ref})
	requireOK(t, err)
	second := b
	second.IssueID = newer.ID
	got, err := s.IssueDeliveries(t.Context(), []stateport.IssueBranch{b, second})
	requireOK(t, err)
	if got[b] != "released" || got[second] != "none" {
		t.Fatal(got)
	}
}
