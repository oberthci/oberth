package service_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func createWorkspace(t *testing.T, p *peopleFixture, q apicontract.IssueCreateArgs) model.Issue {
	t.Helper()
	q.Body = new("description")
	call, err := p.f.s.PrepareIssueCreate(t.Context(), adminCaller(), q)
	result, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return *result.Issue
}

func TestMilestoneChildrenRespectIssueAuthorization(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			registerIssueUpstream(t, p, "other")
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "product", Kind: "milestone", Upstream: "global"})
			visible := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "visible", Kind: "milestone", Upstream: "origin", Milestone: &root.ID})
			hidden := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "hidden", Kind: "milestone", Upstream: "other", Milestone: &root.ID})
			one := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "visible task", Upstream: "origin", Milestone: &visible.ID, Labels: []string{"verified"}})
			createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "hidden task", Upstream: "other", Milestone: &hidden.ID, Labels: []string{"verified"}})
			query := apicontract.IssueListArgs{Milestone: root.ID, Label: "VERIFIED", State: "all"}
			page, ids := listIssueIDs(t, p, query)
			if !slices.Equal(ids, []int64{one.ID}) || page.Counts.Open != 1 || page.Total != 1 || page.Offset != 0 || page.NextBefore != 0 || page.NextAfter != 0 {
				t.Fatal("hidden child affected scoped page", page)
			}
			call, err := p.f.s.PrepareIssueList(t.Context(), adminCaller(), query)
			page, err = execute(t.Context(), call, err)
			if err != nil || page.Total != 2 || page.Counts.Open != 2 {
				t.Fatal(page, err)
			}
			_, err = p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: root.ID})
			requireCode(t, err, publicerr.NotFound)
			update, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: one.ID, Milestone: &root.ID})
			_, err = execute(t.Context(), update, err)
			requireCode(t, err, publicerr.NotFound)
			_, err = p.f.s.PrepareIssueCreate(t.Context(), workerCaller(), apicontract.IssueCreateArgs{Title: "forbidden", Body: new("body"), Kind: "milestone", Upstream: "global"})
			requireCode(t, err, publicerr.Forbidden)
		})
	}
}

func TestMilestoneToolsEditAndClose(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "release", Kind: "milestone", Upstream: "origin", Due: new("2026-12-31")})
			one := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "task", Upstream: "origin", Milestone: &root.ID, Labels: []string{" Initial "}, AddLabels: []string{"next"}, RemoveLabels: []string{"initial"}})
			if root.Due != "2026-12-31" || !slices.Equal(one.Labels, []string{"next"}) {
				t.Fatal(root, one)
			}
			update, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: one.ID, ExpectedRevision: &one.Revision, Labels: []string{"SET"}, AddLabels: []string{"added"}, RemoveLabels: []string{"set"}})
			result, err := execute(t.Context(), update, err)
			if err != nil || !slices.Equal(result.Issue.Labels, []string{"added"}) {
				t.Fatal(result, err)
			}
			update, err = p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: one.ID, ExpectedRevision: &one.Revision, AddLabels: []string{"stale"}})
			_, err = execute(t.Context(), update, err)
			requireCode(t, err, publicerr.Conflict)
			checkWorkspaceClose(t, p, root, one)
		})
	}
}

func TestIssueCreateRejectsWorkspaceInputs(t *testing.T) {
	p := people(t)
	for _, q := range []apicontract.IssueCreateArgs{
		{Kind: "ci"}, {Kind: "unknown"}, {Due: new("2026-12-31")},
		{Kind: "milestone", Due: new("2026-02-29")}, {Labels: []string{"<unsafe>"}},
	} {
		q.Title, q.Body, q.Upstream = "task", new("body"), "origin"
		_, err := p.f.s.PrepareIssueCreate(t.Context(), workerCaller(), q)
		requireCode(t, err, publicerr.InvalidInput)
	}
}

func TestManualIssueRepositoryAndMilestoneScope(t *testing.T) {
	p := people(t)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "release", Kind: "milestone", Upstream: "origin"})
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "component", Repo: repository, Milestone: &root.ID})
	if issue.Repo != repository || issue.Upstream != "origin" {
		t.Fatal(issue)
	}
	for _, q := range []apicontract.IssueCreateArgs{
		{Kind: "milestone", Repo: repository},
		{Repo: repository, Upstream: "other"},
	} {
		q.Title, q.Body = "task", new("body")
		_, err := p.f.s.PrepareIssueCreate(t.Context(), adminCaller(), q)
		requireCode(t, err, publicerr.InvalidInput)
	}
}

func TestMilestoneLinkRechecksTargetScopeAtWrite(t *testing.T) {
	p := people(t)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "release", Kind: "milestone", Upstream: "origin"})
	one := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "task", Upstream: "origin"})
	link, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: one.ID, Milestone: &root.ID})
	if err != nil {
		t.Fatal(err)
	}
	move, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: root.ID, Upstream: new("global")})
	_, err = execute(t.Context(), move, err)
	if err != nil {
		t.Fatal(err)
	}
	_, err = link(t.Context())
	requireCode(t, err, publicerr.NotFound)
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: one.ID})
	got, err := execute(t.Context(), get, err)
	if err != nil || got.Milestone != nil || got.Revision != one.Revision {
		t.Fatal("refused link changed child", got, err)
	}
}

func checkWorkspaceClose(t *testing.T, p *peopleFixture, root, one model.Issue) {
	t.Helper()
	closeCall, err := p.f.s.PrepareIssueClose(t.Context(), workerCaller(), apicontract.IssueCloseArgs{ID: root.ID})
	_, err = execute(t.Context(), closeCall, err)
	if err == nil || publicerr.Classify(err).Reason() != "milestone has open issues" {
		t.Fatal(err)
	}
	update, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: one.ID, Labels: []string{}, Milestone: new(int64(0))})
	result, err := execute(t.Context(), update, err)
	if err != nil || len(result.Issue.Labels) != 0 || result.Issue.Milestone != nil {
		t.Fatal(result, err)
	}
	update, err = p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: root.ID, Due: new("")})
	result, err = execute(t.Context(), update, err)
	if err != nil || result.Issue.Due != "" {
		t.Fatal(result, err)
	}
	closeCall, err = p.f.s.PrepareIssueClose(t.Context(), workerCaller(), apicontract.IssueCloseArgs{ID: root.ID})
	result, err = execute(t.Context(), closeCall, err)
	if err != nil || result.State != model.IssueClosed {
		t.Fatal(result, err)
	}
}
