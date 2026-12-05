package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// A fresh committed generation on every call is the cache's worst case. The
// atomic invalidation models the existing commit hint; no write/fsync is timed.
func BenchmarkServerReadChurn(b *testing.B) {
	s := benchmarkStore(b)
	id := seedServerReads(b, s)
	meter := meterServerReaders(b, s)
	for _, name := range []string{"run_list_3", "run_wait_poll"} {
		b.Run(name, func(b *testing.B) {
			start := meter.queries.Load() + meter.controls.Load()
			b.ReportAllocs()
			for b.Loop() {
				s.eventGeneration.Add(1)
				var err error
				if name == "run_list_3" {
					_, err = s.Runs(b.Context(), stateport.RunFilter{Repositories: []string{"origin/team/repo"}, Limit: 3})
				} else {
					_, err = s.RunState(b.Context(), id)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(meter.queries.Load()+meter.controls.Load()-start)/float64(b.N), "SQL/op")
		})
	}
}
