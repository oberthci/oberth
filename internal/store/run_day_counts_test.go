package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunDayCountsSeekRecentHistory(t *testing.T) {
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := testStore(t)
			seedUncachedRunList(t, s, count)
			day := time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)
			for _, ref := range []string{"", "refs/heads/main", "refs/heads/held"} {
				f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Ref: ref}, TodaySince: day}
				q, args := runDayCountQuery(f)
				rows, scans, steps := holdSQLWork(t, s, q, args)
				t.Logf("runs=%d ref=%q rows=%d fullscan=%d steps=%d", count, ref, rows, scans, steps)
				if rows != 1 || scans > 20 || steps > 2000 {
					t.Fatal("daily population scanned historical finishes", rows, scans, steps)
				}
			}
		})
	}
}
