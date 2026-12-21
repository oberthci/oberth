package contracttest

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func checkRunIssueLinks(t *testing.T, f RunFixture) {
	b := batchFor(t, f, RunCase{ID: "mentioned-issues", Ref: "refs/heads/land/trial"})
	branch := stateport.IssueBranch{Repo: b.Repository, Ref: b.Runs[0].Request.Ref}
	a := stateport.Action{Actor: b.Actor.Identity}
	f.Repository(t, "origin/team/other")

	create := func(title, repo, upstream, ref string) int64 {
		t.Helper()
		issue, err := f.Port.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: title, Repo: repo, Upstream: upstream, Branch: ref})
		mustRun(t, err)
		return issue.ID
	}
	branchID := create("branch issue", b.Repository, "origin", branch.Ref)
	mentionID := create("commit issue", b.Repository, "origin", "")
	_ = create("unmentioned issue", b.Repository, "origin", "")
	foreignID := create("other repo issue", "origin/team/other", "origin", branch.Ref)
	b.Runs[0].Request.CommitIssueIDs = []int64{foreignID, mentionID, branchID, mentionID}
	first, err := f.Port.AcceptBatch(t.Context(), b)
	mustRun(t, err)
	if len(first.Runs) != 1 {
		t.Fatal("wanted one accepted run", first.Runs)
	}
	run := first.Runs[0]
	check := func(scope stateport.IssueScope, branch stateport.IssueBranch, runID string, want ...int64) {
		t.Helper()
		issues, more, err := f.Port.RunIssuesForRun(t.Context(), scope, branch, runID)
		mustRun(t, err)
		var ids []int64
		for _, issue := range issues {
			ids = append(ids, issue.ID)
			if issue.Title == "" {
				t.Fatal("issue link lost its title", issue)
			}
		}
		if more || !slices.Equal(ids, want) {
			t.Fatalf("links = %v, more = %v, want %v", ids, more, want)
		}
	}
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	check(scope, branch, run.ID, mentionID, branchID)
	check(scope, stateport.IssueBranch{Repo: b.Repository}, run.ID, mentionID, branchID)
	check(stateport.IssueScope{Upstreams: []string{"elsewhere"}}, branch, run.ID)

	mustRun(t, f.Port.Finish(t.Context(), a, stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: stepmodel.RunFailed}))
	next := batchFor(t, f, RunCase{ID: "rerun-mentioned-issues", Ref: run.Ref})
	next.Runs[0].RerunOf = run.ID
	rerun, err := f.Port.AcceptBatch(t.Context(), next)
	mustRun(t, err)
	check(scope, branch, rerun.Runs[0].ID, mentionID, branchID)
}
