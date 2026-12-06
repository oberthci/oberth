package store

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// Model retained repository history with forty measured steps per finished run.
func BenchmarkTypicalCPUHistory(b *testing.B) {
	for _, runs := range []int{100, 400, 1600} {
		b.Run(fmt.Sprint(runs), func(b *testing.B) {
			s := benchmarkStore(b)
			names := seedCPUHistoryBenchmark(b, s, runs)
			b.ReportAllocs()
			for b.Loop() {
				got, err := s.TypicalCPU(b.Context(), 1, names)
				if err != nil || len(got) != 40 || got["step-00"] != .08 {
					b.Fatal("history changed", got, err)
				}
			}
		})
	}
}

func seedCPUHistoryBenchmark(b *testing.B, s *Store, runs int) []string {
	b.Helper()
	tx, err := s.writer.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(query string, args ...any) {
		b.Helper()
		if _, err := tx.ExecContext(b.Context(), query, args...); err != nil {
			b.Fatal(err)
		}
	}
	exec(`INSERT INTO upstreams(name,org,kind,base_url,key_name) VALUES('origin','team','git','https://oberth.ci','source')`)
	exec(`INSERT INTO repositories(id,upstream,name,canonical) VALUES(1,'origin','team/repo','origin/team/repo')`)
	var names []string
	var steps []stepmodel.RunStep
	for i := range 40 {
		name := fmt.Sprintf("step-%02d", i)
		names = append(names, name)
		steps = append(steps, stepmodel.RunStep{Path: name, Name: name, Status: stepmodel.StepPassed})
	}
	value := encode(stepmodel.NativeTiming{Attempts: []stepmodel.NativeAttemptTiming{{PodUID: "pod", Containers: []stepmodel.NativeContainerTiming{{Name: "main", CPU: &stepmodel.CPUUsage{CPUSeconds: .8, WallSeconds: 10}}}}}})
	for i := range runs {
		id := fmt.Sprintf("run-%d", i)
		exec(`INSERT INTO runs(id,repo_id,ref,status,release,origin,summary,step_count,steps_planned_exact,steps_pending) VALUES(?,1,'refs/heads/main','passed',0,'{}','{}',40,1,0)`, id)
		exec(`INSERT INTO native_steps VALUES(?,?)`, id, encode(steps))
		for _, path := range names {
			exec(`INSERT INTO native_timing VALUES(?,'step',?,?)`, id, path, value)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return names
}
