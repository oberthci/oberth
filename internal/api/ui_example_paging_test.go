package api_test

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// Browser count probes use limit=1 above the newest issue. The example must
// return an empty page there, just like the store, rather than the oldest row.
func TestUIExamplePageCursorEdges(t *testing.T) {
	rows := []model.Issue{{ID: 90}, {ID: 60}, {ID: 20}}
	for _, tc := range []struct {
		name          string
		before, after int64
		ids           []int64
		offset        int
	}{
		{name: "above newest", after: 90, offset: 0},
		{name: "beyond newest", after: 100, offset: 0},
		{name: "nearest newer", after: 20, ids: []int64{60}, offset: 1},
		{name: "below oldest", before: 20, offset: 3},
		{name: "nearest older", before: 90, ids: []int64{60}, offset: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := apicontract.IssuePage{}
			examplePage(&page, rows, apicontract.IssueListArgs{Before: tc.before, After: tc.after, Limit: 1})
			ids := []int64{}
			for _, issue := range page.Issues {
				ids = append(ids, issue.ID)
			}
			if !slices.Equal(ids, tc.ids) || page.Offset != tc.offset || page.Total != len(rows) {
				t.Fatalf("ids=%v offset=%d total=%d", ids, page.Offset, page.Total)
			}
		})
	}
}
