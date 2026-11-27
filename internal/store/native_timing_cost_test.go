package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func BenchmarkNativeTimingWorkflowOnly(b *testing.B) {
	s := benchmarkStore(b)
	id := seedRunView(b, s, 1)
	_, err := s.writer.ExecContext(b.Context(), `UPDATE runs SET origin=? WHERE id=?`, encode(model.RunOrigin{WorkflowUID: "workflow"}), id)
	if err != nil {
		b.Fatal(err)
	}
	at := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	value := stepmodel.NativeTiming{WorkflowUID: "workflow", Process: "process", Sequence: 1, Cutoff: &at}
	err = s.SaveNativeTiming(b.Context(), stateport.NativeTimingBatch{
		RunID: id, Workflow: value, Steps: map[string]stepmodel.NativeTiming{"step-00": value},
		Details: []stateport.NativeDetail{stateport.BoundNativeDetail(strings.Repeat("detail", 1000))},
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		value.Sequence++
		if err := s.SaveNativeTiming(b.Context(), stateport.NativeTimingBatch{RunID: id, Workflow: value}); err != nil {
			b.Fatal(err)
		}
	}
	last, err := s.WorkflowTiming(b.Context(), id)
	if err != nil || last.Sequence != value.Sequence {
		b.Fatal("workflow receipt did not commit", last.Sequence, value.Sequence, err)
	}
}
