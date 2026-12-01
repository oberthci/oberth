package store

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingSelectedWriteSnapshot(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "selected-write")
	probe := probeProgressWriter(t, s)
	queries, err := prepareTimingStatements(t.Context(), s.writer, s.readers)
	requireOK(t, err)
	original := s.timing
	s.timing = queries
	t.Cleanup(func() { s.timing = original; requireOK(t, queries.close()) })
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	detail := stateport.BoundNativeDetail("shared native detail")
	batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{}, Details: []stateport.NativeDetail{detail, detail}}
	for i := range 32 {
		batch.Steps[fmt.Sprint("step-", i)] = value
	}
	for sequence := uint64(1); sequence <= 2; sequence++ {
		batch.Workflow.Sequence = sequence
		for path, step := range batch.Steps {
			step.Sequence = sequence
			batch.Steps[path] = step
		}
		probe.take()
		requireOK(t, s.SaveNativeTiming(t.Context(), batch))
		if reads := probe.take(); len(reads) != 1 {
			t.Fatal("receipt batch repeated selected row reads", len(reads))
		}
	}
	// An older batch must use the committed snapshot rather than overwrite it.
	batch.Workflow.Sequence = 1
	for path, step := range batch.Steps {
		step.Sequence = 1
		batch.Steps[path] = step
	}
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	page, err := s.RunTiming(t.Context(), r.ID, []string{"step-0", "step-31"})
	requireOK(t, err)
	if page.Workflow.Sequence != 2 || page.Steps["step-0"].Sequence != 2 || page.Steps["step-31"].Sequence != 2 {
		t.Fatal("selected snapshot lost sequence ordering", page)
	}
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM native_timing WHERE run_id=? AND kind='detail'`, r.ID).Scan(&count))
	if count != 1 {
		t.Fatal("duplicate detail consumed dictionary entries", count)
	}
}

func TestRunTimingReusesPreparedPageAcrossRuns(t *testing.T) {
	s := testStore(t)
	runs := make([]stateport.Run, 100)
	for i := range runs {
		r, _ := accepted(t, s, fmt.Sprint("page-run-", i))
		binding := runBinding(r)
		binding.Workflow.Name = fmt.Sprint("workflow-", i)
		binding.Workflow.UID = fmt.Sprint("uid-", i)
		requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, binding))
		r, err := s.Run(t.Context(), r.ID)
		requireOK(t, err)
		runs[i] = r
		value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
		requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{"first": value, "second": value}}))
	}
	probe := probeQueries(t, s)
	probe.takePrepares()
	for i, r := range runs {
		paths := []string{"first"}
		if i%2 == 0 {
			paths = append(paths, "second")
		}
		page, err := s.RunTiming(t.Context(), r.ID, paths)
		requireOK(t, err)
		if page.Workflow.WorkflowUID != r.Origin.NativeUID() || len(page.Steps) != len(paths) {
			t.Fatal("page reused another run or selection", i, page)
		}
		if reads := probe.take(); len(reads) != 1 {
			t.Fatal("page acquired multiple snapshots", reads)
		}
	}
	if prepares := probe.takePrepares(); len(prepares) != 0 {
		t.Fatal("page reparsed statements across runs", len(prepares))
	}
	// Reuse must retain no receipt values between snapshots.
	r := runs[99]
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 2}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{"second": value}}))
	page, err := s.RunTiming(t.Context(), r.ID, []string{"first", "second"})
	requireOK(t, err)
	if page.Workflow.Sequence != 2 || page.Steps["first"].Sequence != 1 || page.Steps["second"].Sequence != 2 {
		t.Fatal("prepared page reused stale receipts", page)
	}
}
