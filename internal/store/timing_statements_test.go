package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingReuseKeepsTriggersAndBindings(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r := timingRun(t, s, "reuse")
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "process", Sequence: 1}
	batch := stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{"build": value}}
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	_, err := s.writer.ExecContext(t.Context(), `CREATE TABLE timing_write_count(n INTEGER NOT NULL);
INSERT INTO timing_write_count VALUES(0);
CREATE TRIGGER count_timing_updates AFTER UPDATE ON native_timing
BEGIN UPDATE timing_write_count SET n=n+1; END`)
	requireOK(t, err)
	value.Sequence = 2
	batch.Workflow, batch.Steps["build"] = value, value
	requireOK(t, s.SaveNativeTiming(t.Context(), batch))
	var writes int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT n FROM timing_write_count`).Scan(&writes))
	if writes != 2 {
		t.Fatal("cached writes skipped a new trigger", writes)
	}
	batch.Workflow.Sequence = 3
	value.Sequence, value.WorkflowUID = 3, "foreign"
	batch.Steps["build"] = value
	if err := s.SaveNativeTiming(t.Context(), batch); err == nil {
		t.Fatal("cached statement accepted a foreign step")
	}
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT n FROM timing_write_count`).Scan(&writes))
	steps, err := s.NativeTiming(t.Context(), r.ID, []string{"build"})
	requireOK(t, err)
	workflow, err := s.WorkflowTiming(t.Context(), r.ID)
	requireOK(t, err)
	if writes != 2 || steps["build"].Sequence != 2 || workflow.Sequence != 2 {
		t.Fatal("refused cached write changed retained receipts", writes, steps, workflow)
	}
}
