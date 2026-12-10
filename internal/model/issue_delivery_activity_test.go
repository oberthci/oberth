package model

import (
	"fmt"
	"testing"
	"time"
)

func TestIssueDeliveryActivityRequiresReceiptsAndRecordedAncestry(t *testing.T) {
	p := Promotion{ID: "p", Repo: "origin/team/app", SourceRef: "topic", TargetRef: "main", ResultSHA: "first", Status: PromotionPassed}
	d := Publication{Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: PublicationDelivered}
	release := Publication{Repo: p.Repo, Release: &ReleaseReceipt{Tag: "v1", CommitSHA: "second"}, Status: PublicationDelivered}
	rows := IssueDeliveryHistory([]Promotion{p}, []Publication{release})[p.Repo][p.SourceRef]
	if len(rows) != 0 {
		t.Fatal("passing promotion alone was called delivered", rows)
	}
	rows = IssueDeliveryHistory([]Promotion{p}, []Publication{d, release})[p.Repo][p.SourceRef]
	if len(rows) != 1 || rows[0].Status != "landed" {
		t.Fatal("unrelated release was called delivered", rows)
	}
	descendant := Promotion{Repo: p.Repo, ResultSHA: "second", BaseSHA: "first", Status: PromotionPassed}
	rows = IssueDeliveryHistory([]Promotion{p, descendant}, []Publication{d, release})[p.Repo][p.SourceRef]
	if len(rows) != 2 || rows[1].Status != "released" {
		t.Fatal("recorded release ancestry omitted", rows)
	}
	d.ObjectSHA = "unrelated"
	if rows = IssueDeliveryHistory([]Promotion{p, descendant}, []Publication{d, release})[p.Repo][p.SourceRef]; len(rows) != 0 {
		t.Fatal("wrong landing receipt accepted", rows)
	}
}

func TestIssueDeliveryActivityBoundsRowsWithoutDroppingAncestry(t *testing.T) {
	const repo = "origin/team/app"
	promotions := []Promotion{{ID: "old", Repo: repo, SourceRef: "topic", TargetRef: "main", ResultSHA: "old-code", Status: PromotionPassed}}
	pubs := []Publication{{Repo: repo, PromotionID: "old", Ref: "main", ObjectSHA: "old-code", CommitSHA: new("old-code"), Status: PublicationDelivered}}
	// The old landing remains ancestry even after 70 newer landings fill history.
	for i := 0; i < 70; i++ {
		sha := fmt.Sprint(i)
		promotions = append(promotions, Promotion{ID: sha, Repo: repo, SourceRef: "topic", TargetRef: "main", ResultSHA: sha, BaseSHA: "old-code", Status: PromotionPassed})
		pubs = append(pubs, Publication{Repo: repo, PromotionID: sha, Ref: "main", ObjectSHA: sha, CommitSHA: new(sha), Status: PublicationDelivered, UpdatedAt: time.Unix(int64(i+1), 0)})
	}
	pubs = append(pubs, Publication{Repo: repo, Status: PublicationDelivered, UpdatedAt: time.Unix(100, 0), Release: &ReleaseReceipt{Tag: "v2", CommitSHA: "old-code"}})
	rows := IssueDeliveryHistory(promotions, pubs)[repo]["topic"]
	if len(rows) != 50 || rows[0].Status != "released" || rows[0].Summary != "Published release v2" {
		t.Fatal("bounded history lost old landing ancestry", rows)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Time.After(rows[i-1].Time) {
			t.Fatal("history not newest first", rows)
		}
	}
	// A receipt in a sibling repository cannot release this repository's branch.
	pubs[len(pubs)-1].Repo = "private/team/app"
	rows = IssueDeliveryHistory(promotions, pubs)[repo]["topic"]
	if rows[0].Status != "landed" {
		t.Fatal("foreign release accepted", rows)
	}
	pubs = pubs[:len(pubs)-1]
	for i := 0; i < 70; i++ {
		pubs = append(pubs, Publication{Repo: repo, Status: PublicationDelivered, UpdatedAt: time.Unix(int64(200+i), 0), Release: &ReleaseReceipt{Tag: fmt.Sprint(i), CommitSHA: "old-code"}})
	}
	rows = IssueDeliveryHistory(promotions, pubs)[repo]["topic"]
	if len(rows) != 50 || rows[0].Summary != "Published release 69" || rows[49].Summary != "Published release 20" {
		t.Fatal("release projection not bounded newest-first", rows)
	}

}
