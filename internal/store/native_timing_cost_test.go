package store

import (
	"strings"
	"syscall"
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
	cpu := timingBenchmarkCPU(b)
	for b.Loop() {
		value.Sequence++
		if err := s.SaveNativeTiming(b.Context(), stateport.NativeTimingBatch{RunID: id, Workflow: value}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric((timingBenchmarkCPU(b)-cpu)/float64(b.N), "cpu-ns/op")
	last, err := s.WorkflowTiming(b.Context(), id)
	if err != nil || last.Sequence != value.Sequence {
		b.Fatal("workflow receipt did not commit", last.Sequence, value.Sequence, err)
	}
}

func timingBenchmarkCPU(b *testing.B) float64 {
	b.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		b.Fatal(err)
	}
	return float64(usage.Utime.Sec+usage.Stime.Sec)*1e9 + float64(usage.Utime.Usec+usage.Stime.Usec)*1e3
}
