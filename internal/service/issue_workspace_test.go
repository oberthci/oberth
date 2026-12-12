package service_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func listIssueIDs(t *testing.T, p *peopleFixture, q apicontract.IssueListArgs) (apicontract.IssuePage, []int64) {
	t.Helper()
	call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), q)
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, v := range page.Issues {
		ids = append(ids, v.ID)
	}
	return page, ids
}

// Newer and older pages meet exactly, each reply places its page in the
// total, and a cursor is offered only toward issues that exist.
func TestIssueListPagesBothWaysWithPosition(t *testing.T) {
	t.Parallel()
	p := people(t)
	ids := []int64{}
	for range 5 {
		ids = append(ids, createTask(t, p, "origin", "queued work").ID)
	}
	slices.Reverse(ids)
	for _, test := range []struct {
		name         string
		q            apicontract.IssueListArgs
		want         []int64
		offset       int
		newer, older int64
	}{
		{"first", apicontract.IssueListArgs{Limit: 2}, ids[0:2], 0, 0, ids[1]},
		{"older", apicontract.IssueListArgs{Limit: 2, Before: ids[1]}, ids[2:4], 2, ids[2], ids[3]},
		{"oldest", apicontract.IssueListArgs{Limit: 2, Before: ids[3]}, ids[4:5], 4, ids[4], 0},
		{"newer from the oldest", apicontract.IssueListArgs{Limit: 2, After: ids[4]}, ids[2:4], 2, ids[2], ids[3]},
		{"newer reaches the first", apicontract.IssueListArgs{Limit: 2, After: ids[2]}, ids[0:2], 0, 0, ids[1]},
	} {
		page, got := listIssueIDs(t, p, test.q)
		if !slices.Equal(got, test.want) || page.Total != 5 || page.Offset != test.offset || page.NextAfter != test.newer || page.NextBefore != test.older {
			t.Fatalf("%s: ids %v offset %d newer %d older %d", test.name, got, page.Offset, page.NextAfter, page.NextBefore)
		}
	}
	_, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{Before: ids[1], After: ids[3]})
	requireCode(t, err, publicerr.InvalidInput)
}

func TestIssueBlockedReasonAndView(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkBlockedIssue(t, real) })
	}
}

func TestIssueWaitingReasonPersistsAcrossEdits(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkLegacyWaitingEditable(t, real) })
	}
}

func checkLegacyWaitingEditable(t *testing.T, real bool) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	row := importRecord(42)
	row.State, row.WorkStatus, row.ClosedAt = model.IssueOpen, model.IssueWaiting, nil
	row.WaitingReason = "Needs owner input"
	_, err := importCall(t, p, importArgs(t, row))
	if err != nil {
		t.Fatal(err)
	}
	page, _ := listIssueIDs(t, p, apicontract.IssueListArgs{View: "blocked"})
	if len(page.Issues) != 1 || page.Issues[0].WaitingReason != "Needs owner input" {
		t.Fatal(page)
	}
	appendCall, appendErr := p.f.s.PrepareIssueAppend(t.Context(), adminCaller(), apicontract.IssueAppendArgs{ID: 42, Text: "legacy note"})
	if _, appendErr = execute(t.Context(), appendCall, appendErr); appendErr != nil {
		t.Fatal(appendErr)
	}
	for _, patch := range []apicontract.IssueUpdateArgs{
		{ID: 42, Title: new("renamed legacy work")},
		{ID: 42, WorkStatus: new("")},
		{ID: 42, WorkStatus: new("waiting"), WaitingReason: new("Needs owner input")},
	} {
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), patch)
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
	call, err := p.f.s.PrepareIssueAppend(t.Context(), adminCaller(), apicontract.IssueAppendArgs{ID: 42, Text: "legacy note"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
}

func checkBlockedIssue(t *testing.T, real bool) {
	t.Helper()
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
	}
	p.f.restart(t)
	issue := createTask(t, p, "origin", "blocked work")
	leaseStatus(t, p, workerCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, WorkStatus: new("")})
	assertIssueReadView(t, p, issue.ID, "backlog")
	rejectBlockedReasons(t, p, issue.ID)
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, WorkStatus: new("waiting"), WaitingReason: new("Needs owner input"), WaitingDetail: new("Longer detail belongs on the issue, separately from its row.")})
	result, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if result.Issue.WaitingReason != "Needs owner input" || result.Issue.WaitingDetail == "" {
		t.Fatal(result)
	}
	assertIssueReadView(t, p, issue.ID, "blocked")
	page, ids := listIssueIDs(t, p, apicontract.IssueListArgs{View: "blocked"})
	if len(ids) != 1 || ids[0] != issue.ID || page.Counts.Views["blocked"] != 1 {
		t.Fatal(page)
	}
	assertBlockedListDetail(t, p, issue.ID, page.Issues[0])
	for _, view := range []string{"idle", "review", "working", "merged"} {
		_, ids = listIssueIDs(t, p, apicontract.IssueListArgs{View: view})
		if len(ids) != 0 {
			t.Fatal(view, ids)
		}
	}
}

func rejectBlockedReasons(t *testing.T, p *peopleFixture, id int64) {
	t.Helper()
	for _, reason := range []*string{nil, new(""), new("   "), new("line\nbreak"), new("01234567890123456789012345678901234567890")} {
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: id, WorkStatus: new("waiting"), WaitingReason: reason})
		if _, err = execute(t.Context(), call, err); err == nil {
			t.Fatal("blocked transition accepted missing or invalid reason")
		}
	}
}

func assertIssueReadView(t *testing.T, p *peopleFixture, id int64, want string) {
	t.Helper()
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: id})
	issue, err := execute(t.Context(), get, err)
	if err != nil || issue.View != want {
		t.Fatal("detail view differs", issue.View, want, err)
	}
	many, err := p.f.s.PrepareIssueGetMany(t.Context(), workerCaller(), apicontract.IssueGetManyArgs{IDs: []int64{id}})
	page, err := execute(t.Context(), many, err)
	if err != nil || len(page.Issues) != 1 {
		t.Fatal(page, err)
	}
	if page.Issues[0].Issue == nil || page.Issues[0].Issue.View != want {
		t.Fatal("get-many view differs", page)
	}
}

func assertBlockedListDetail(t *testing.T, p *peopleFixture, id int64, row model.Issue) {
	t.Helper()
	if row.WaitingReason != "Needs owner input" || row.WaitingDetail != "" {
		t.Fatal("list row includes detail or lost its reason", row)
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: id})
	detail, err := execute(t.Context(), get, err)
	if err != nil || detail.WaitingDetail == "" || detail.WaitingReason != "Needs owner input" {
		t.Fatal("detail lost authored reason or detail", detail, err)
	}
}
