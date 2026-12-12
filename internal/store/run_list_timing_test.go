package store

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunListAfterCommitTiming(t *testing.T) {
	if os.Getenv("LISTPAGE_TIMING") == "" {
		t.Skip("opt-in first-read measurement")
	}
	s, repos := listCostFixture(t)
	for _, limit := range []int{50, 100} {
		for _, scope := range [][]string{nil, repos} {
			for _, mode := range []string{"history", "latest ref", "latest repository"} {
				f := stateport.RunFilter{Limit: limit, Repositories: scope, Latest: mode == "latest ref", LatestRepository: mode == "latest repository"}
				var old, newTimes []time.Duration
				for range 5 {
					commitListNoise(t, s)
					q, args := originalRunListQuery(f, 0)
					start := time.Now() //nolint:forbidigo // Diagnostic measurement, no wall-time assertions.
					differentialHistory(t, s, q, args)
					old = append(old, time.Since(start)) //nolint:forbidigo // Record first read after a verified commit.
					commitListNoise(t, s)
					start = time.Now() //nolint:forbidigo // Diagnostic measurement, no wall-time assertions.
					_, err := s.Runs(t.Context(), f)
					requireOK(t, err)
					newTimes = append(newTimes, time.Since(start)) //nolint:forbidigo // Record first read after a verified commit.
				}
				slices.Sort(old)
				slices.Sort(newTimes)
				t.Logf("%s limit=%d scope=%d old median=%s max=%s new median=%s max=%s", mode, limit, len(scope), old[2], old[4], newTimes[2], newTimes[4])
			}
		}
	}
	if path := os.Getenv("LISTPAGE_TIMING_DB"); path != "" {
		_, err := s.writer.ExecContext(t.Context(), "VACUUM INTO ?", path)
		requireOK(t, err)
	}
}
