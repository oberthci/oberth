package service_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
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
