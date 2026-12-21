package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunListAggregatesMatchUnrestrictedSelector(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 173)
	cutoff := time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)
	held := stateport.RunListHoldObserver(&cutoff, func(r stateport.Run) bool { return r.Sequence%3 == 0 })
	for _, tc := range uncachedRunListFilters() {
		for _, repos := range [][]string{nil, {}, {"origin/team/repo1"}, {"origin/team/repo1", "origin/team/repo2"}} {
			for _, cursor := range []int64{0, 1, 119, 173, 900} {
				for _, newer := range []bool{false, true} {
					f := tc.filter
					f.SelectedRepos, f.Before, f.Newer, f.Limit = repos, cursor, newer, 7
					t.Run(fmt.Sprintf("%s/%v/%d/%t", tc.name, repos, cursor, newer), func(t *testing.T) {
						want, err := s.readRunList(t.Context(), runListRead{filter: f, observe: held})
						requireOK(t, err)
						got, err := s.readRunList(t.Context(), runListRead{filter: f, holdSince: &cutoff, observe: held})
						requireOK(t, err)
						if encode(got) != encode(want) {
							t.Fatalf("aggregate changed answer\ngot %s\nwant %s", encode(got), encode(want))
						}
					})
				}
			}
		}
	}
}
