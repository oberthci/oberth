package fake

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestIssueBatchReleaseClosesOnlyDirectBranch(t *testing.T) {
	f, now := importReleaseFixture(t)
	for id := int64(1); id <= 2; id++ {
		branch := "refs/heads/topic"
		if id == 2 {
			branch = "refs/heads/another"
		}
		issue := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: "batch work", State: model.IssueOpen, Upstream: "origin", Repo: "origin/team/repo", Branch: branch, CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour), Occurrences: 1}
		if err := f.data.saveIssue(issue); err != nil {
			t.Fatal(err)
		}
	}
	p := f.data.promotions["p"]
	p.IssueIDs = []int64{2}
	f.data.promotions["p"] = p
	if err := f.data.closeReleasedIssues(p.Repo, "publisher"); err != nil {
		t.Fatal(err)
	}
	if f.data.issues[1].State != model.IssueClosed || f.data.issues[2].State != model.IssueOpen {
		t.Fatal("batch attribution changed the direct-only closure rule")
	}
}

func TestIssueBatchLaterRevertKeepsDirectAndLegacyRules(t *testing.T) {
	f, now := importReleaseFixture(t)
	p := f.data.promotions["p"]
	issue := model.Issue{ID: 1, Kind: model.IssueManual, State: model.IssueOpen, Repo: p.Repo, Upstream: "origin", CreatedAt: now.Add(-time.Hour)}
	if err := f.data.saveIssue(issue); err != nil {
		t.Fatal(err)
	}
	p.IssueIDs = []int64{1}
	p.IssueCommits = map[int64][]string{1: {"fix"}}
	f.data.promotions[p.ID] = p
	f.data.promotions["revert"] = model.Promotion{ID: "revert", Repo: p.Repo, TargetRef: p.TargetRef, BaseSHA: p.ResultSHA, ResultSHA: "reverted", Status: model.PromotionPassed, RevertedCommits: []string{"fix"}}
	release := f.data.publications["release"]
	release.Release.CommitSHA = "reverted"
	f.data.publications["release"] = release
	q := stateport.IssueBranch{IssueID: 1, Repo: p.Repo}
	if got := f.data.issueDelivery(q); got != "merged" {
		t.Fatal("fake released reverted batch work", got)
	}
	q.Ref = p.SourceRef
	if got := f.data.issueDelivery(q); got != "released" {
		t.Fatal("revert changed direct-link rule", got)
	}
	p.IssueCommits = nil
	f.data.promotions[p.ID] = p
	q.Ref = ""
	if got := f.data.issueDelivery(q); got != "released" {
		t.Fatal("revert changed legacy batch rule", got)
	}
}
