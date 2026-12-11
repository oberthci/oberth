package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueExplicitLinkRespectsReceiveDeletion(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	old := deliveryRun(t, s, issueDeliveryRun{"released-before-deletion", "released", stepmodel.RunPassed})
	deliverIssueRun(t, s, old)
	now = now.Add(time.Hour)
	_, template := accepted(t, s, "deletion-template")
	q := template.Request.Clone()
	q.ReceiveID, q.Ref, q.PreviousSHA = "delete-released-ref", old.Ref, old.ObjectSHA
	requireOK(t, recordDeletion(t, s, deletionForTest(q)))
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	a := stateport.Action{Actor: "operator"}
	issue, err := fresh.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "explicit current ref", Upstream: "origin"})
	requireOK(t, err)
	linked, err := fresh.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &old.Repo, Branch: &old.Ref})
	requireOK(t, err)
	if linked.State != model.IssueOpen || linked.ReleasedIn != "" {
		t.Fatal("deleted ref accepted its historical release", linked)
	}
	q.ReceiveID, q.PreviousSHA = "recreate-released-ref", ""
	q.ObjectSHA, q.CommitSHA = old.ObjectSHA, old.CommitSHA
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}})
	requireOK(t, err)
	linked, err = fresh.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: &old.Ref})
	requireOK(t, err)
	if linked.State != model.IssueClosed || linked.ReleasedIn != "v-"+old.ID {
		t.Fatal("recreated current ref lost explicit historical release acceptance", linked)
	}
}
