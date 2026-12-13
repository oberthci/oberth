package model

import (
	"slices"
	"testing"
)

func TestBatchRevertInvalidatesEveryPartOfIssue(t *testing.T) {
	const repo = "origin/team/repo"
	p := []Promotion{
		{ID: "first", Repo: repo, TargetRef: "main", ResultSHA: "first", Status: PromotionPassed, IssueIDs: []int64{1}, IssueCommits: map[int64][]string{1: {"fix-a", "fix-b"}}},
		{ID: "revert", Repo: repo, TargetRef: "main", BaseSHA: "first", ResultSHA: "reverted", Status: PromotionPassed, RevertedCommits: []string{"fix-a"}},
		{ID: "last", Repo: repo, TargetRef: "main", BaseSHA: "reverted", ResultSHA: "last", Status: PromotionPassed, IssueIDs: []int64{1, 2}, IssueCommits: map[int64][]string{1: {"fix-d"}, 2: {"fix-c"}}},
	}
	got := PromotionReleaseIssues(p, repo, "last")
	if len(got["first"]) != 0 || slices.Contains(got["last"], int64(1)) || !slices.Contains(got["last"], int64(2)) {
		t.Fatal("a partially reverted issue still counted", got)
	}
}

func TestBatchUnknownEvidenceOnlyAffectsLaterSameTarget(t *testing.T) {
	const repo = "origin/team/repo"
	for _, mode := range []string{"before", "later", "other target", "other repository"} {
		t.Run(mode, func(t *testing.T) {
			p := []Promotion{{ID: "fix", Repo: repo, TargetRef: "main", BaseSHA: "base", ResultSHA: "fix", Status: PromotionPassed, IssueIDs: []int64{1}, IssueCommits: map[int64][]string{1: {"fix-sha"}}}}
			unknown := Promotion{ID: "unknown", Repo: repo, TargetRef: "main", BaseSHA: "fix", ResultSHA: "last", Status: PromotionPassed, BatchUncertain: true}
			head := "last"
			switch mode {
			case "before":
				unknown.BaseSHA = ""
				unknown.ResultSHA = "base"
				head = "fix"
			case "other target":
				unknown.TargetRef = "other"
			case "other repository":
				unknown.Repo = "else/team/repo"
				head = "fix"
			}
			got := PromotionReleaseIssues(append(p, unknown), repo, head)
			if slices.Contains(got["fix"], int64(1)) != (mode != "later") {
				t.Fatal("uncertainty crossed promotion ancestry or target", got)
			}
		})
	}
}
