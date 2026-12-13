package fake

import (
	"github.com/oberthci/oberth/internal/model"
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
