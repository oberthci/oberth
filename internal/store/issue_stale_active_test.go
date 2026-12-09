package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestIssueGroupCountsStaleActiveOnly(t *testing.T) {
	for _, state := range []string{"open", "closed"} {
		for _, status := range []string{"todo", "active", "waiting", "review", "landed", "released"} {
			c := issueGroupCounts(state, status, 3, 2)
			want := 0
			if state == "open" && status == "active" {
				want = 2
			}
			if c.StaleActive != want {
				t.Fatalf("%s/%s stale active %d, want %d", state, status, c.StaleActive, want)
			}
			var sum model.IssueCounts
			sum.Add(c)
			sum.Add(c)
			if sum.StaleActive != 2*want {
				t.Fatal("parent aggregate lost stale active", sum)
			}
		}
	}
}
