package model

import (
	"fmt"
	"slices"
	"testing"
)

func TestBatchReleaseProjectionSkipsRedundantAncestry(t *testing.T) {
	const repo = "origin/team/repo"
	p := make([]Promotion, 1000)
	for i := range p {
		p[i] = Promotion{ID: fmt.Sprint("p", i), Repo: repo, TargetRef: "refs/heads/main", BaseSHA: fmt.Sprint("result", i-1), ResultSHA: fmt.Sprint("result", i), Status: PromotionPassed}
	}
	p[0].IssueIDs = []int64{42}
	p[0].IssueCommits = map[int64][]string{42: {"fix"}}
	measure := func() float64 {
		return testing.AllocsPerRun(1, func() { _ = PromotionReleaseIssues(p, repo, p[len(p)-1].ResultSHA) })
	}
	baseline := measure()
	for _, kind := range []string{"unrelated", "repeated revert", "uncertain"} {
		t.Run(kind, func(t *testing.T) {
			setBatchReleaseNegativeEvidence(p, kind)
			got := PromotionReleaseIssues(p, repo, p[len(p)-1].ResultSHA)
			if slices.Contains(got[p[0].ID], int64(42)) != (kind == "unrelated") {
				t.Fatal("wrong release attribution", got)
			}
			allocations := measure()
			t.Logf("base %.0f; %s %.0f allocations", baseline, kind, allocations)
			if allocations > baseline+200 {
				t.Fatal("ancestry allocations repeat for irrelevant or already-invalidated evidence")
			}
		})
	}
}

func setBatchReleaseNegativeEvidence(p []Promotion, kind string) {
	for i := range p {
		if i > 0 && i%10 == 0 {
			p[i].RevertedCommits = nil
			p[i].BatchUncertain = kind == "uncertain"
			if kind != "uncertain" {
				sha := "other"
				if kind == "repeated revert" {
					sha = "fix"
				}
				p[i].RevertedCommits = []string{sha}
			}
		}
	}
}
