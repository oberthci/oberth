package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueDerivedLiveRunScopeAndAuthority(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	run, _ := accepted(t, s, "derived-run")
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "derive state", Upstream: "origin", Repo: run.Repo, Branch: "topic"})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET ref='refs/heads/topic',origin=json_set(origin,'$.trigger','branch') WHERE id=?`, run.ID)
	requireOK(t, err)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	before := independentHead(t, s.readers)
	checkDerivedRunViews(t, s, scope)
	checkDerivedReadOnly(t, s, issue.ID, before)
	// Run-only state does not fence another authorized editor.
	_, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "reviewer"}, model.IssuePatch{ID: issue.ID, Title: new("edited while running")})
	requireOK(t, err)
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || page.Counts.Views[model.IssueViewInProgress] != 1 {
		t.Fatal("edit changed the live view", page)
	}
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed' WHERE id=?`, run.ID)
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
	now = now.Add(model.IssueLeaseDuration)
	page, err = s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "idle", Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || page.Counts.Idle != 1 {
		t.Fatal("expiry did not immediately become Idle", page)
	}
	// A same-ID fix branch in a different repository cannot supply work evidence.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='running',ref=? WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", issue.ID), run.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET revision=revision+1,repo='private/team/repo',value=json_set(value,'$.repo','private/team/repo') WHERE id=?`, issue.ID)
	requireOK(t, err)
	page, err = s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 0 {
		t.Fatal("foreign run supplied work evidence")
	}
}

func TestIssueWorkerDisplayForRunWithoutClaim(t *testing.T) {
	s := testStore(t)
	run, _ := accepted(t, s, "issue-agent")
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "run work", Upstream: "origin", Repo: run.Repo, Branch: "topic"})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET ref='refs/heads/topic',origin=json_set(origin,'$.actor','dev-box-agy') WHERE id=?`, run.ID)
	requireOK(t, err)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	before := independentHead(t, s.readers)
	for _, filter := range []string{"", "AGY@DEV-BOX", "dev-box-agy"} {
		page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{Workspace: true, View: "in-progress", Agent: filter, Limit: 20})
		requireOK(t, err)
		if page.Total != 1 || len(page.Issues) != 1 || !slices.Equal(page.Suggestions.Agents, []string{"agy@dev-box"}) {
			t.Fatalf("filter %q got %d issues and suggestions %v", filter, page.Total, page.Suggestions.Agents)
		}
		row := page.Issues[0]
		if row.Agent != "agy" || row.Host != "dev-box" || row.RunAgent != "dev-box-agy" || row.Lock != nil {
			t.Fatalf("run label or authority changed: %+v", row)
		}
	}
	checkDerivedReadOnly(t, s, issue.ID, before)
}

func TestIssueLiveRunsUseExistingIndex(t *testing.T) {
	s := testStore(t)
	plan := boundQueryPlan(t, s, issueRunningQuery, []any{encode([]string{"origin/team/repo"})})
	if !strings.Contains(plan, "run_repo_status") {
		t.Fatal("live run read lost its index", plan)
	}
}

func checkDerivedRunViews(t *testing.T, s *Store, scope stateport.IssueScope) {
	t.Helper()
	for _, view := range []string{"open", "in-progress", "idle", "closed", "backlog"} {
		page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{State: "all", View: view, Limit: 20, Workspace: true})
		requireOK(t, err)
		want := 0
		if view == "open" || view == "in-progress" {
			want = 1
		}
		if !slices.Equal([]int{page.Total, len(page.Issues), page.Counts.Views[model.IssueViewInProgress], page.Counts.Views["in-progress"], page.Workspace.Counts.Views[model.IssueViewInProgress]}, []int{want, want, 1, 1, 1}) {
			t.Fatalf("%s: %+v", view, page)
		}
		if len(page.LeaseAgents) != 0 || page.Workspace.Counts.Agents != 0 {
			t.Fatal("run invented a claimant")
		}
		if want > 0 && (page.Issues[0].View != "in-progress" || page.Issues[0].Lock != nil) {
			t.Fatal("run invented claim authority", page.Issues[0])
		}
	}
}

func checkDerivedReadOnly(t *testing.T, s *Store, id int64, before stateport.AuditHead) {
	t.Helper()
	detail, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, id)
	requireOK(t, err)
	if detail.WorkspaceView(s.options.Clock()) != "in-progress" || detail.Lock != nil {
		t.Fatal("detail disagrees", detail)
	}
	hidden, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{}}, model.IssueFilter{Limit: 20})
	requireOK(t, err)
	if hidden.Total != 0 || hidden.Counts.Views[model.IssueViewInProgress] != 0 {
		t.Fatal("run escaped scope", hidden)
	}
	if independentHead(t, s.readers) != before {
		t.Fatal("state reads wrote audit")
	}
}

func TestIssueLiveTagRunWithoutClaim(t *testing.T) {
	s := testStore(t)
	_, input := accepted(t, s, "tag-seed")
	red := acceptIssueTagRun(t, s, input, "tag-red")
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: red.ID, Revision: red.Revision, Status: stepmodel.RunFailed, ProjectCI: true}))
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	before, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{Kind: model.IssueCI, Limit: 20})
	requireOK(t, err)
	if len(before.Issues) != 1 {
		t.Fatal("CI projection missing", before)
	}
	acceptIssueTagRun(t, s, input, "tag-retry")
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "in-progress", Kind: model.IssueCI, Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || page.Counts.Views[model.IssueViewInProgress] != 1 || page.Issues[0].Lock != nil {
		t.Fatal("live tag run did not derive Working without claim authority", page)
	}
	detail, err := s.ScopedIssue(t.Context(), scope, before.Issues[0].ID)
	requireOK(t, err)
	if detail.WorkspaceView(s.options.Clock()) != "in-progress" {
		t.Fatal("tag run detail differs", detail)
	}
}

func acceptIssueTagRun(t *testing.T, s *Store, input stateport.Acceptance, id string) stateport.Run {
	t.Helper()
	input.Request.ReceiveID = "receive-" + id
	input.Request.Ref = "refs/tags/v1"
	input.Request.Trigger = model.TriggerTag
	view := input.Prepared.View()
	view.RunID, view.Ref, view.Trigger = id, input.Request.Ref, input.Request.Trigger
	var err error
	input.Prepared, err = admissioncontract.Seal(view)
	requireOK(t, err)
	run, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	return run
}
