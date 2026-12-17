package contracttest

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type membershipFixture struct {
	a                                      stateport.Action
	root, child, other, shared, done, free model.Issue
}

// IssueMemberships pins overlap, distinct totals and atomic membership edits in both adapters.
func IssueMemberships(t *testing.T, p MilestonePort) {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	create := func(kind model.IssueKind, title string, ids ...int64) model.Issue {
		t.Helper()
		v, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: kind, Title: title, Upstream: "origin", Milestones: ids})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	root := create(model.IssueMilestone, "Release grouping")
	child := create(model.IssueMilestone, "Component grouping", root.ID)
	other := create(model.IssueMilestone, "Demo grouping")
	shared := create(model.IssueManual, "Shared task", other.ID, root.ID, child.ID, other.ID)
	done := create(model.IssueManual, "Completed task", child.ID)
	free := create(model.IssueManual, "Unassigned task")
	if len(shared.Milestones) != 3 {
		t.Fatal("membership set not normalized", shared.Milestones)
	}
	if err := p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: done.ID, Revision: done.Revision}); err != nil {
		t.Fatal(err)
	}
	f := membershipFixture{a, root, child, other, shared, done, free}
	checkMembershipFilters(t, p, f)
	checkMembershipAuthorization(t, p, f)
	checkMembershipEdits(t, p, f)
	checkConcurrentMembershipAdds(t, p, f)
}

func checkMembershipFilters(t *testing.T, p MilestonePort, f membershipFixture) {
	t.Helper()
	for _, test := range []struct {
		filter model.IssueFilter
		want   []int64
	}{
		{model.IssueFilter{Milestone: f.root.ID}, []int64{f.done.ID, f.shared.ID}},
		{model.IssueFilter{Milestones: []int64{f.root.ID, f.child.ID, f.other.ID}}, []int64{f.done.ID, f.shared.ID}},
		{model.IssueFilter{Milestones: []int64{0, f.other.ID}}, []int64{f.free.ID, f.shared.ID}},
		{model.IssueFilter{Unassigned: true}, []int64{f.free.ID}},
	} {
		filter := test.filter
		filter.Limit = 50
		filter.State = "all"
		filter.Workspace = true
		page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, filter)
		if err != nil {
			t.Fatal(err)
		}
		ids := []int64{}
		for _, v := range page.Issues {
			ids = append(ids, v.ID)
		}
		if !slices.Equal(ids, test.want) || page.Total != len(test.want) {
			t.Fatal("membership filter", filter, ids, page.Total)
		}
		checkMembershipCounts(t, page.Workspace, f.other.ID)
	}
}

func checkMembershipCounts(t *testing.T, w *model.IssueWorkspace, other int64) {
	t.Helper()
	if w.Counts.Open != 2 || w.Counts.Closed != 1 || w.Unassigned.Open != 1 {
		t.Fatal("global totals inflated", w)
	}
	for _, m := range w.Milestones {
		open, closed := 1, 1
		if m.ID == other {
			closed = 0
		}
		if m.Counts.Open != open || m.Counts.Closed != closed {
			t.Fatal("overlapping milestone count", m.ID, m.Counts)
		}
	}
}

func checkMembershipEdits(t *testing.T, p MilestonePort, f membershipFixture) {
	t.Helper()
	updated, err := p.UpdateIssue(t.Context(), f.a, model.IssuePatch{ID: f.shared.ID, ExpectedRevision: &f.shared.Revision, RemoveMilestones: []int64{f.root.ID}, AddMilestones: []int64{f.other.ID}})
	if err != nil || !slices.Equal(updated.Milestones, []int64{f.child.ID, f.other.ID}) {
		t.Fatal("atomic edit", updated.Milestones, err)
	}
	noop, err := p.UpdateIssue(t.Context(), f.a, model.IssuePatch{ID: f.shared.ID, AddMilestones: []int64{f.other.ID}, RemoveMilestones: []int64{f.root.ID}})
	if err != nil || noop.Revision != updated.Revision {
		t.Fatal("set edit not idempotent", noop, err)
	}
	for _, patch := range []model.IssuePatch{
		{ID: f.shared.ID, ExpectedRevision: &f.shared.Revision, Milestones: []int64{}},
		{ID: f.shared.ID, AddMilestones: []int64{999999}, RemoveMilestones: []int64{f.child.ID}},
		{ID: f.root.ID, Milestones: []int64{f.child.ID, f.other.ID}},
		{ID: f.shared.ID, Milestones: []int64{}, AddMilestones: []int64{f.root.ID}},
		{ID: f.shared.ID, AddMilestones: []int64{f.root.ID}, RemoveMilestones: []int64{f.root.ID}},
	} {
		if _, err := p.UpdateIssue(t.Context(), f.a, patch); err == nil {
			t.Fatal("invalid membership edit accepted", patch)
		}
	}
	got, err := p.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, f.shared.ID)
	if err != nil || !slices.Equal(got.Milestones, updated.Milestones) || got.Revision != updated.Revision {
		t.Fatal("failed edit changed memberships", got, err)
	}
	clearMembershipIssue(t, p, f)
}

func checkMembershipAuthorization(t *testing.T, p MilestonePort, f membershipFixture) {
	t.Helper()
	hidden, err := p.CreateIssue(t.Context(), f.a, model.Issue{Kind: model.IssueMilestone, Title: "Other upstream grouping", Upstream: "other"})
	if err != nil {
		t.Fatal(err)
	}
	scoped := stateport.Action{Actor: "lane", Caller: actor.Actor{Identity: "lane", Scope: []string{"origin"}}}
	_, err = p.UpdateIssue(t.Context(), scoped, model.IssuePatch{ID: f.shared.ID, AddMilestones: []int64{hidden.ID}, RemoveMilestones: []int64{f.child.ID}})
	if err == nil || publicerr.Classify(err).Code() != publicerr.NotFound {
		t.Fatal("hidden membership target disclosed", err)
	}
}

func clearMembershipIssue(t *testing.T, p MilestonePort, f membershipFixture) {
	t.Helper()
	cleared, err := p.UpdateIssue(t.Context(), f.a, model.IssuePatch{ID: f.shared.ID, Milestones: []int64{}})
	if err != nil || len(cleared.Milestones) != 0 {
		t.Fatal("empty list did not clear", cleared, err)
	}
	if err := p.DeleteIssue(t.Context(), f.a, stateport.IssueClose{ID: f.shared.ID, Revision: cleared.Revision}); err != nil {
		t.Fatal(err)
	}
}

func checkConcurrentMembershipAdds(t *testing.T, p MilestonePort, f membershipFixture) {
	t.Helper()
	v, err := p.CreateIssue(t.Context(), f.a, model.Issue{Kind: model.IssueManual, Title: "Concurrent grouping work", Upstream: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	start, results := make(chan struct{}), make(chan error, 2)
	for _, id := range []int64{f.root.ID, f.other.ID} {
		go func() {
			<-start
			_, err := p.UpdateIssue(t.Context(), f.a, model.IssuePatch{ID: v.ID, AddMilestones: []int64{id}})
			results <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, v.ID)
	if err != nil || !slices.Equal(got.Milestones, []int64{f.root.ID, f.other.ID}) || got.Revision != v.Revision+2 {
		t.Fatal("concurrent adds lost a membership", got, err)
	}
}
