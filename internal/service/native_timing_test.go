package service_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/nativebinding"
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
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true})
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
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	assertNativeDisclosure(t, got)
	if reader.calls != 1 || !reflect.DeepEqual(reader.paths, []string{"selected"}) || len(got.Steps) != 1 || got.Steps[0].Timing == nil || got.Timing == nil {
		t.Fatal("timing read escaped selected page", reader.paths, got)
	}
	reader.value.WorkflowUID = "foreign"
	got, err = f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Timing != nil || got.Steps[0].Timing != nil {
		t.Fatal("foreign receipt disclosed", got)
	}
}

func TestRunAnswerLeavesFinishedStartsInTheRecord(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed("passed")
	r.Origin.WorkflowUID = "own"
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "unit", Name: "unit", Status: stepmodel.StepPassed}})
	f.c.Timing = &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own", Process: "p", Sequence: 1, Causes: []stepmodel.NativeCauseInterval{
		{Cause: "startup", Source: "pod", Container: "init"}, {Cause: "image", Source: "pod", Container: "main"}, {Cause: "startup", Source: "pod", Container: "main", Open: true}}}}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true})
	if err != nil {
		t.Fatal(err)
	}
	want := []stepmodel.NativeCauseInterval{{Cause: "image", Source: "pod"}, {Cause: "startup", Source: "pod", Open: true}}
	if causes := got.Steps[0].Timing.Causes; !reflect.DeepEqual(causes, want) {
		t.Fatal("answer causes:", causes)
	}
}

// seedCarriedResume stores a resumed run whose plan, built from the shared
// type, carries build and leaves verify to run.
func seedCarriedResume(t *testing.T, f *fixture) stateport.Run {
	t.Helper()
	r := f.seed("passed")
	r.Origin.ResumedFrom, r.Origin.ResumeUID = "earlier", "own"
	plan, err := json.Marshal(nativebinding.ResumePlan{Carried: []string{"build"}, Remaining: []string{"verify"}})
	if err != nil {
		t.Fatal(err)
	}
	r.Origin.ResumePlan = plan
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{
		{Path: "build", Name: "build", Status: stepmodel.StepPassed},
		{Path: "verify", Name: "verify", Status: stepmodel.StepPassed},
	})
	return r
}

func TestRunGetTimingSkipsCarriedSteps(t *testing.T) {
	f := setup(t)
	r := seedCarriedResume(t, f)
	timing := stepmodel.NativeTiming{WorkflowUID: "own", Incomplete: true}
	reader := &timingReadFixture{value: timing, steps: map[string]stepmodel.NativeTiming{"build": timing, "verify": timing}}
	f.c.Timing = reader
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Steps) != 2 || got.Timing == nil {
		t.Fatal("run timing or steps missing", got)
	}
	carried, ran := got.Steps[0], got.Steps[1]
	if carried.Path != "build" || carried.Status != stepmodel.StepPassed || carried.Timing != nil || strings.Contains(carried.Detail, stepmodel.IncompleteTimingHeading) {
		t.Fatal("carried step reported current-run observation coverage", carried)
	}
	if ran.Path != "verify" || ran.Timing == nil || !strings.Contains(ran.Detail, stepmodel.IncompleteTimingHeading) || !reflect.DeepEqual(reader.paths, []string{"verify"}) {
		t.Fatal("current-run observation coverage was lost", ran, reader.paths)
	}
}
