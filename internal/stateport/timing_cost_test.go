package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func BenchmarkNativeTimingBoundedReceipt(b *testing.B) {
	at := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	value := stepmodel.NativeTiming{
		WorkflowUID: "workflow", Process: "process", Sequence: 10, Cutoff: &at,
		Attempts: []stepmodel.NativeAttemptTiming{{
			NodeID: "node", NodeName: "workflow.build", AssignedNode: "assigned", Evicted: true,
			PodUID: "pod", PodName: "pod", PodCreated: &at, ControllerStarted: &at, ControllerFinished: &at,
			Containers: []stepmodel.NativeContainerTiming{{Name: "main", Started: &at, Finished: &at}},
		}},
		Sources: []stepmodel.NativeCoverage{{Source: "workflow", LastTrusted: &at}, {Source: "pod", LastTrusted: &at}, {Source: "node", LastTrusted: &at}},
	}
	for i := range 8 {
		value.Causes = append(value.Causes, stepmodel.NativeCauseInterval{Cause: "memory_pressure", Source: "node", Epoch: uint64(i + 1), First: at, Last: at, Details: []string{"digest"}})
	}
	value = BoundNativeTiming(value, "build")
	wantAttempts, wantCauses := len(value.Attempts), len(value.Causes)
	b.ReportAllocs()
	for b.Loop() {
		bounded := BoundNativeTiming(value, "build")
		if bounded.WorkflowUID != value.WorkflowUID || len(bounded.Attempts) != wantAttempts || len(bounded.Causes) != wantCauses {
			b.Fatal("bounded receipt lost retained facts")
		}
	}
}
