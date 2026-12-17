package service_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type priorityIssueReads struct {
	service.IssueStore
	filters []model.IssueFilter
	scopes  []stateport.IssueScope
	failure error
}

func (s *priorityIssueReads) ScopedIssues(ctx context.Context, scope stateport.IssueScope, f model.IssueFilter) (stateport.IssuePage, error) {
	s.filters = append(s.filters, f)
	s.scopes = append(s.scopes, scope)
	if f.Priority == "" && s.failure != nil {
		return stateport.IssuePage{}, s.failure
	}
	return s.IssueStore.ScopedIssues(ctx, scope, f)
}

func TestIssuePriorityWorkspaceReadScope(t *testing.T) {
	p := people(t)
	reads := &priorityIssueReads{IssueStore: p.f.c.People.Issues}
	p.f.c.People.Issues = reads
	p.f.restart(t)
	query := "&workspace=true&priority=high,medium&upstreams=origin&repo=" + repository + "&kind=manual&label=ready&query=needle&milestones=7,0&before=90&view=review"
	readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), query)
	if len(reads.filters) != 2 {
		t.Fatalf("want one filtered read and one unfiltered priority read, got %v", reads.filters)
	}
	want := reads.filters[0]
	want.Priority, want.Workspace, want.WorkspaceMilestone = "", false, 0
	want.Limit, want.Before, want.After = 1, 0, 0
	if !reflect.DeepEqual(reads.filters[1], want) || !reflect.DeepEqual(reads.scopes[0], reads.scopes[1]) {
		t.Fatal("priority totals lost other selectors or authority", reads.filters, reads.scopes)
	}
	reads.filters = nil
	readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), "&workspace=true")
	readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), "&priority=low")
	if len(reads.filters) != 2 {
		t.Fatal("unfiltered workspace and row-only reads must stay single reads", reads.filters)
	}
}

func TestIssuePriorityWorkspaceRESTCounts(t *testing.T) {
	p := issueUpstreamPeople(t, true)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Example milestone", Kind: "milestone", Upstream: "origin"})
	base := apicontract.IssueCreateArgs{Title: "Needle task", Repo: repository, Milestones: []int64{root.ID}, Labels: []string{"ready"}}
	for _, priority := range []string{"high", "medium", "low"} {
		q := base
		q.Priority = &priority
		createWorkspace(t, p, q)
	}
	seedPriorityExclusions(t, p, base)
	query := fmt.Sprintf("&workspace=true&repo=%s&milestone=%d&label=ready&query=needle&kind=manual", repository, root.ID)
	for _, priority := range []string{"high,medium", "low", "high,medium,low", ""} {
		page := readUpstreamIssuePage(t, p, milestoneHTTPCaller(false), query+"&priority="+priority)
		if [3]int{page.Counts.High, page.Counts.Medium, page.Counts.Low} != [3]int{1, 1, 1} {
			t.Fatalf("%q: priority totals must include every open priority in scope: %+v", priority, page.Counts)
		}
		filtered, _ := listIssueIDs(t, p, apicontract.IssueListArgs{Workspace: true, Repo: repository, Milestone: root.ID, Label: "ready", Query: "needle", Kind: "manual", Priority: priority})
		want := 3
		switch priority {
		case "high,medium":
			want = 2
		case "low":
			want = 1
		}
		if page.Total != want || len(page.Issues) != want || page.Counts.Open != want || !reflect.DeepEqual(page.Workspace, filtered.Workspace) {
			t.Fatal("unfiltered totals changed rows, tabs or milestone progress", priority, page)
		}
	}
}

func TestIssuePriorityWorkspaceReadFailure(t *testing.T) {
	p := people(t)
	want := errors.New("priority totals unavailable")
	reads := &priorityIssueReads{IssueStore: p.f.c.People.Issues, failure: want}
	p.f.c.People.Issues = reads
	p.f.restart(t)
	call, err := p.f.s.Views().Issues.Handler.Prepare(t.Context(), workerCaller(), apicontract.IssueListArgs{Workspace: true, Priority: "high,medium"})
	_, err = execute(t.Context(), call, err)
	if !errors.Is(err, want) {
		t.Fatal("count failure must not become false zeros", err)
	}
}

func seedPriorityExclusions(t *testing.T, p *peopleFixture, base apicontract.IssueCreateArgs) {
	t.Helper()
	for _, field := range []string{"query", "label", "milestone", "repo", "closed"} {
		q := base
		q.Priority = new("low")
		switch field {
		case "query":
			q.Title = "Other task"
		case "label":
			q.Labels = nil
		case "milestone":
			q.Milestones = nil
		case "repo":
			q.Repo, q.Upstream = "", "origin"
		}
		issue := createWorkspace(t, p, q)
		if field == "closed" {
			call, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: issue.ID})
			if _, err = execute(t.Context(), call, err); err != nil {
				t.Fatal(err)
			}
		}
	}
}
