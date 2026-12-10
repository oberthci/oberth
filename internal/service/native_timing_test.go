package service_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type timingReadFixture struct {
	value stepmodel.NativeTiming
	paths []string
	calls int
	steps map[string]stepmodel.NativeTiming
}

func (f *timingReadFixture) RunTiming(_ context.Context, run string, paths []string) (stateport.NativeTimingBatch, error) {
	f.calls++
	f.paths = append([]string{}, paths...)
	values := map[string]stepmodel.NativeTiming{}
	for _, path := range paths {
		values[path] = f.value
	}
	if f.steps != nil {
		values = f.steps
	}
	return stateport.NativeTimingBatch{RunID: run, Workflow: f.value, Steps: values}, nil
}

func TestNativeTimingReadRequiresSelectedReceipt(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed("passed")
	r.Origin.WorkflowUID = "own"
	f.store.native.SeedRun(r)
	legacy := stepmodel.NativeTiming{WorkflowUID: "own", Process: "unproved", Sequence: 99}
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "first", Name: "first", Status: stepmodel.StepPassed, Timing: &legacy}, {Path: "second", Name: "second", Status: stepmodel.StepPassed, Timing: &legacy}})
	f.c.Timing = &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own", Process: "p", Sequence: 1}, steps: map[string]stepmodel.NativeTiming{}}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.Timing == nil || len(got.Steps) != 2 {
		t.Fatal("selected workflow receipt or page missing", got)
	}
	for _, step := range got.Steps {
		if step.Timing != nil {
			t.Fatal("unproved step timing bypassed receipt read", step)
		}
	}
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

func TestTimingCaveatsOncePerRunAndEndpointsPerStep(t *testing.T) {
	f := setup(t)
	r := f.seed("passed")
	r.Origin.WorkflowUID = "own"
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "first", Name: "first", Status: stepmodel.StepPassed, Detail: "first diagnostic"}, {Path: "second", Name: "second", Status: stepmodel.StepPassed, Detail: "second diagnostic"}})
	value := stepmodel.NativeTiming{WorkflowUID: "own", Attempts: []stepmodel.NativeAttemptTiming{{Inconsistent: true, Containers: []stepmodel.NativeContainerTiming{{Inconsistent: true}, {Inconsistent: true}}}, {Inconsistent: true}}, Gaps: []stepmodel.NativeObservationGap{{Source: "pod"}}, Omitted: stepmodel.NativeOmissions{Attempts: 1}}
	f.c.Timing = &timingReadFixture{value: value}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	text := got.Detail
	for _, step := range got.Steps {
		text += "\n" + step.Detail
		assertStepTimingFacts(t, step)
	}

	for _, caveat := range []string{"observation coverage may be incomplete", "Native attempt clocks are inconsistent", "Native container clocks are inconsistent", "Observation gaps remain unknown", "Some native timing evidence was not retained"} {
		if strings.Count(text, caveat) != 1 || !strings.Contains(got.Detail, caveat) {
			t.Fatalf("caveat %q should occur once at run level: %s", caveat, text)
		}
	}
}

func assertStepTimingFacts(t *testing.T, step stepmodel.RunStep) {
	t.Helper()
	if !strings.Contains(step.Detail, "native detail restricted") || strings.Count(step.Detail, "queued observed: unknown") != 2 || strings.Count(step.Detail, "attempt clocks: inconsistent") != 2 || strings.Count(step.Detail, "container clocks: inconsistent") != 2 || step.Timing == nil || !step.Timing.Attempts[0].Inconsistent {
		t.Fatal("step facts lost", step)
	}
	for _, fact := range []string{"observation gaps: unknown", "timing evidence: omitted"} {
		if !strings.Contains(step.Detail, fact) {
			t.Fatal("step timing facts lost", fact, step.Detail)
		}
	}
}
