package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunTimingReadsOneSelectedSnapshot(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	r := timingRun(t, s, "timing-page")
	v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 1}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{"selected": v, "outside": v}}))
	// Unselected receipts and dictionary text cannot affect a page read.
	_, err := s.writer.ExecContext(t.Context(), `UPDATE native_timing SET value='invalid' WHERE kind='step' AND path='outside'`)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_timing VALUES(?,'detail','private','invalid')`, r.ID)
	requireOK(t, err)
	probe := probeQueries(t, s)
	for _, paths := range [][]string{{"selected"}, nil, {}} {
		page, err := s.RunTiming(t.Context(), r.ID, paths)
		requireOK(t, err)
		if page.Workflow.Sequence != 1 || len(page.Steps) != len(paths) || len(page.Details) != 0 {
			t.Fatal("receipt read escaped its page", page)
		}
		if queries := probe.take(); len(queries) != 1 {
			t.Fatal("receipt page acquired multiple snapshots", queries)
		}
	}
	if _, err := s.RunTiming(t.Context(), r.ID, []string{"outside"}); err == nil {
		t.Fatal("selected corrupt receipt accepted")
	}
}
