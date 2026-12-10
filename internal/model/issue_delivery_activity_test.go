package model

import "testing"

func TestIssueDeliveryActivityRequiresReceiptsAndRecordedAncestry(t *testing.T) {
	p := Promotion{ID: "p", Repo: "origin/team/app", SourceRef: "topic", TargetRef: "main", ResultSHA: "first", Status: PromotionPassed}
	d := Publication{Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: PublicationDelivered}
	release := Publication{Repo: p.Repo, Release: &ReleaseReceipt{Tag: "v1", CommitSHA: "second"}, Status: PublicationDelivered}
	rows := IssueDeliveryActivity(p.Repo, p.SourceRef, []Promotion{p}, []Publication{release})
	if len(rows) != 0 {
		t.Fatal("passing promotion alone was called delivered", rows)
	}
	rows = IssueDeliveryActivity(p.Repo, p.SourceRef, []Promotion{p}, []Publication{d, release})
	if len(rows) != 1 || rows[0].Status != "landed" {
		t.Fatal("unrelated release was called delivered", rows)
	}
	descendant := Promotion{Repo: p.Repo, ResultSHA: "second", BaseSHA: "first", Status: PromotionPassed}
	rows = IssueDeliveryActivity(p.Repo, p.SourceRef, []Promotion{p, descendant}, []Publication{d, release})
	if len(rows) != 2 || rows[1].Status != "released" {
		t.Fatal("recorded release ancestry omitted", rows)
	}
	d.ObjectSHA = "unrelated"
	if rows = IssueDeliveryActivity(p.Repo, p.SourceRef, []Promotion{p, descendant}, []Publication{d, release}); len(rows) != 0 {
		t.Fatal("wrong landing receipt accepted", rows)
	}
}
