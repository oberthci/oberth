package model

import (
	"slices"
	"testing"
	"time"
)

// The page names these orders below each list.
func TestIssueListOrderByView(t *testing.T) {
	t.Parallel()
	at := func(hour int) time.Time { return time.Date(2026, 12, 20, hour, 0, 0, 0, time.UTC) }
	for _, c := range []struct {
		name, view string
		rows       []IssueListOrder
		want       []int64
	}{
		{"closed time, newest first", IssueViewClosed, []IssueListOrder{
			{ID: 4, View: IssueViewClosed, Priority: IssueHigh, Changed: at(9), Closed: at(1)},
			{ID: 3, View: IssueViewClosed, Priority: IssueLow, Changed: at(5), Closed: at(3)},
			{ID: 1, View: IssueViewClosed, Priority: IssueHigh, Changed: at(7), Closed: at(2)},
			{ID: 2, View: IssueViewClosed, Priority: IssueLow, Changed: at(6), Closed: at(2)},
		}, []int64{3, 2, 1, 4}},
		{"priority, then most recently left", IssueViewIdle, []IssueListOrder{
			{ID: 1, View: IssueViewIdle, Priority: IssueLow, Changed: at(9), IdleSince: at(9)},
			{ID: 2, View: IssueViewIdle, Priority: IssueHigh, Changed: at(8), IdleSince: at(1)},
			{ID: 3, View: IssueViewIdle, Priority: IssueHigh, Changed: at(2), IdleSince: at(2)},
		}, []int64{3, 2, 1}},
		{"state, priority, then recent", IssueViewOpen, []IssueListOrder{
			{ID: 1, View: IssueViewTodo, Priority: IssueHigh, Changed: at(9)},
			{ID: 2, View: IssueViewIdle, Priority: IssueHigh, Changed: at(8)},
			{ID: 3, View: IssueViewInProgress, Priority: IssueMedium, Changed: at(1)},
			{ID: 4, View: IssueViewInProgress, Priority: IssueHigh, Changed: at(1)},
			{ID: 5, View: IssueViewInProgress, Priority: IssueHigh, Changed: at(2)},
		}, []int64{5, 4, 3, 2, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			slices.SortFunc(c.rows, IssueFilter{View: c.view}.CompareListOrder)
			got := make([]int64, len(c.rows))
			for i, row := range c.rows {
				got[i] = row.ID
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("order %v, want %v", got, c.want)
			}
		})
	}
}
