package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestNativeTimingGroupIsAtomicBoundAndSilent(t *testing.T) {
	s := testStore(t)
	a := timingRun(t, s, "group-a")
	b, _ := accepted(t, s, "group-b")
	binding := runBinding(b)
	binding.Workflow.Name, binding.Workflow.UID = "workflow-b", "uid-b"
	requireOK(t, s.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, binding))
	b, err := s.Run(t.Context(), b.ID)
	requireOK(t, err)
	batches := []stateport.NativeTimingBatch{
		{RunID: a.ID, Workflow: stepmodel.NativeTiming{WorkflowUID: a.Origin.NativeUID(), Process: "p", Sequence: 1}},
		{RunID: b.ID, Workflow: stepmodel.NativeTiming{WorkflowUID: "foreign", Process: "p", Sequence: 1}},
	}
	watch := s.Subscribe(stateport.ChangeScope{All: true})
	defer watch.Close()
	head := independentHead(t, s.readers)
	before, err := s.Events(t.Context(), stateport.EventFilter{Limit: 500})
	requireOK(t, err)
	if err := s.SaveNativeTimings(t.Context(), batches); err == nil {
		t.Fatal("foreign group receipt accepted")
	}
	value, err := s.WorkflowTiming(t.Context(), a.ID)
	requireOK(t, err)
	if value.Sequence != 0 {
		t.Fatal("failed group committed a prefix", value)
	}
	batches[1].Workflow.WorkflowUID = b.Origin.NativeUID()
	s.metrics.transaction.mu.Lock()
	count := s.metrics.transaction.count
	s.metrics.transaction.mu.Unlock()
	requireOK(t, s.SaveNativeTimings(t.Context(), batches))
	s.metrics.transaction.mu.Lock()
	delta := s.metrics.transaction.count - count
	s.metrics.transaction.mu.Unlock()
	if delta != 1 {
		t.Fatal("due runs did not share one writer transaction", delta)
	}
	requireOK(t, s.SaveNativeTimings(t.Context(), batches))
	for _, batch := range batches {
		value, err := s.WorkflowTiming(t.Context(), batch.RunID)
		requireOK(t, err)
		if value.Sequence != 1 {
			t.Fatal("valid group receipt missing", batch.RunID, value)
		}
	}
	after, err := s.Events(t.Context(), stateport.EventFilter{Limit: 500})
	requireOK(t, err)
	current, err := s.Run(t.Context(), a.ID)
	requireOK(t, err)
	if before.LatestID != after.LatestID || independentHead(t, s.readers) != head || current.Revision != a.Revision {
		t.Fatal("group changed public or control state")
	}
	assertHint(t, watch, false)
	if err := s.SaveNativeTimings(t.Context(), make([]stateport.NativeTimingBatch, stateport.NativeTimingBatchLimit+1)); err == nil {
		t.Fatal("unbounded receipt group accepted")
	}
}
