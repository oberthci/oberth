package service_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueRequestedBacklogPaging(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			checkRequestedBacklogPaging(t, real)
		})
	}
}

func checkRequestedBacklogPaging(t *testing.T, real bool) {
	t.Helper()
	p := issueUpstreamPeople(t, real)
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Requested phase", Kind: "milestone", Upstream: "origin"})
	var ids []int64
	for range 3 {
		row := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Requested task", Upstream: "origin", Priority: new("backlog"), Milestones: []int64{root.ID}})
		ids = append(ids, row.ID)
	}
	q := apicontract.IssueListArgs{Priority: "backlog", Workspace: true, MatchingMilestones: true, Milestones: []int64{root.ID}, Limit: 1}
	var got []int64
	for range 3 {
		page, rowIDs := listIssueIDs(t, p, q)
		checkRequestedBacklogPage(t, page, len(got))
		got = append(got, rowIDs...)
		if len(got) == 3 && page.NextBefore != 0 {
			t.Fatal("last page has an older cursor", page)
		}
		q.Before = page.NextBefore
	}
	slices.Reverse(ids)
	if !slices.Equal(got, ids) {
		t.Fatal("backlog order, duplicate or omitted row", got, ids)
	}
}

func checkRequestedBacklogPage(t *testing.T, page apicontract.IssuePage, offset int) {
	t.Helper()
	if page.Total != 3 || page.Offset != offset || len(page.Issues) != 1 || page.Counts.Views["backlog"] != 3 || page.Counts.Views["open"] != 0 {
		t.Fatalf("requested backlog rows/counts: %+v", page)
	}
	if page.Milestones == nil || len(*page.Milestones) != 1 || (*page.Milestones)[0].Count != 3 {
		t.Fatalf("requested backlog milestone counts: %+v", page)
	}
}
