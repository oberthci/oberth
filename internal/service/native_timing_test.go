package service_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type timingReadFixture struct {
	value stepmodel.NativeTiming
	paths []string
	calls int
}

func (f *timingReadFixture) RunTiming(_ context.Context, run string, paths []string) (stateport.NativeTimingBatch, error) {
	f.calls++
	f.paths = append([]string{}, paths...)
	values := map[string]stepmodel.NativeTiming{}
	for _, path := range paths {
		values[path] = f.value
	}
	return stateport.NativeTimingBatch{RunID: run, Workflow: f.value, Steps: values}, nil
}

func TestNativeTimingReadIsPagedBoundAndWithholdsInternalReferences(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed("passed")
	r.Origin.WorkflowUID = "own"
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "first", Name: "first", Status: stepmodel.StepPassed}, {Path: "selected", Name: "selected", Status: stepmodel.StepPassed}})
	reader := &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own", Process: "process-SENTINEL", Sequence: 9, Incomplete: true, Attempts: []stepmodel.NativeAttemptTiming{{NodeID: "node-SENTINEL", NodeName: "name-SENTINEL", PodName: "pod-SENTINEL", PodUID: "uid-SENTINEL", QueuedSource: "source-SENTINEL", Containers: []stepmodel.NativeContainerTiming{{Name: "container-SENTINEL", CommandSource: "command-SENTINEL"}}}}, Causes: []stepmodel.NativeCauseInterval{{Cause: "image", Source: "pod", PodUID: "pod-SENTINEL", Details: []string{"digest-SENTINEL"}}, {Cause: "cause-SENTINEL", Source: "pod"}}, Sources: []stepmodel.NativeCoverage{{Source: "source-SENTINEL"}}, Gaps: []stepmodel.NativeObservationGap{{Source: "source-SENTINEL"}}}}
	f.c.Timing = reader
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	assertNativeDisclosure(t, got)
	if reader.calls != 1 || !reflect.DeepEqual(reader.paths, []string{"selected"}) || len(got.Steps) != 1 || got.Steps[0].Timing == nil || got.Timing == nil {
		t.Fatal("timing read escaped selected page", reader.paths, got)
	}
	reader.value.WorkflowUID = "foreign"
	got, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Timing != nil || got.Steps[0].Timing != nil {
		t.Fatal("foreign receipt disclosed", got)
	}
}
