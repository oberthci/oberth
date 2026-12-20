package api_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

// A cursor that has departed the selection returns the first page.
func TestUIExamplePageCursorEdges(t *testing.T) {
	for _, tc := range []struct {
		before, after int64
		start, end    int
	}{{0, 90, 0, 0}, {0, 100, 0, 1}, {0, 20, 1, 2}, {20, 0, 3, 3}, {90, 0, 1, 2}, {10, 0, 0, 1}} {
		filter := model.IssueFilter{Before: tc.before, After: tc.after, Limit: 1}
		start, end := model.IssueListWindow([]int64{90, 60, 20}, filter)
		if start != tc.start || end != tc.end {
			t.Errorf("cursor %v window=%d:%d", tc, start, end)
		}
	}
}
