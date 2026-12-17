package service_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type detailMilestoneProbe struct {
	service.IssueStore
	calls int
	fail  bool
}

func (p *detailMilestoneProbe) ScopedIssues(ctx context.Context, scope stateport.IssueScope, f model.IssueFilter) (stateport.IssuePage, error) {
	if f.Workspace {
		p.calls++
		if p.fail {
			return stateport.IssuePage{}, errors.New("private aggregate failure")
		}
	}
	return p.IssueStore.ScopedIssues(ctx, scope, f)
}

func TestIssueDetailMilestoneFailurePreservesBody(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Plan", Kind: "milestone", Upstream: "origin"})
			issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Task", Upstream: "origin", Milestones: []int64{root.ID}})
			probe := &detailMilestoneProbe{IssueStore: p.f.c.People.Issues, fail: true}
			p.f.c.People.Issues = probe
			p.f.restart(t)
			got, wire := readIssueDetail(t, p, issue.ID)
			if got.Body != issue.Body || got.Revision != issue.Revision || !got.UpdatedAt.Equal(issue.UpdatedAt) {
				t.Fatal("aggregate failure changed authored data", got)
			}
			if _, ok := wire["milestone_summary"]; ok {
				t.Fatal("failed aggregate invented summary")
			}
			if string(wire["milestone_summary_reason"]) != `"Milestone progress unavailable"` || probe.calls != 1 {
				t.Fatal("missing bounded aggregate reason", wire, probe.calls)
			}
		})
	}
}

func TestIssueDetailMilestoneOnlyOnFullActivityRead(t *testing.T) {
	p := people(t)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Plan", Kind: "milestone", Upstream: "origin"})
	issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Task", Upstream: "origin", Milestones: []int64{root.ID}})
	probe := &detailMilestoneProbe{IssueStore: p.f.c.People.Issues}
	p.f.c.People.Issues = probe
	p.f.restart(t)
	for _, activity := range []string{"", "6h", "24h"} {
		call, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: issue.ID, Activity: activity})
		got, err := execute(t.Context(), call, err)
		if err != nil || got.MilestoneSummary != nil || probe.calls != 0 {
			t.Fatal("non-UI read paid for aggregate", activity, got, err, probe.calls)
		}
	}
	readIssueDetail(t, p, issue.ID)
	if probe.calls != 1 {
		t.Fatal("full activity read must request one aggregate", probe.calls)
	}
}

func TestIssueDetailMilestoneUsesOwnProgress(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			p := issueUpstreamPeople(t, real)
			root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Plan", Kind: "milestone", Upstream: "origin"})
			child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Component", Kind: "milestone", Upstream: "origin", Milestones: []int64{root.ID}})
			createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Task", Upstream: "origin", Milestones: []int64{child.ID}})
			for _, milestone := range []model.Issue{root, child} {
				got, _ := readIssueDetail(t, p, milestone.ID)
				if got.MilestoneSummary == nil {
					t.Fatal("milestone lost own progress", milestone.ID)
				}
				summary := got.MilestoneSummary
				if summary.ID != milestone.ID || summary.Title != milestone.Title || summary.Counts == nil || summary.Counts.Open != 1 {
					t.Fatal("milestone shows parent instead of own progress", summary)
				}
			}
		})
	}
}
