package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStepCountsUseCompleteHistory(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Steps = []stepmodel.RunStep{{Path: "build", Name: "build"}, {Path: "", Name: "root"}, {Path: "build/child", Name: "build"}, {Path: "plain", Name: "plain"}}
	r.Assistance = model.AssistHistory{Count: 207, Steps: []string{"build", ""},
		StepCounts: map[string]int64{"build": 205, "": 2},
		Cycles:     []model.AssistCycle{{Sequence: 1, Step: "build"}, {Sequence: 2, Step: ""}}}
	f.store.native.SeedRun(r)
	reader := &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "port", Sequence: 1}}
	f.c.Timing = reader
	f.restart(t)
	for _, after := range []int64{0, 1} {
		call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID, AssistAfter: after, AssistLimit: 1})
		got, err := execute(t.Context(), call, err)
		if err != nil || len(got.Steps) != 4 || len(got.AssistCycles) != 1 || got.AssistCount != 207 || got.Timing == nil || reader.calls != int(after+1) {
			t.Fatalf("paged run: %+v, %v", got, err)
		}
		for i, want := range []int64{205, 2, 0, 0} {
			if got.Steps[i].AssistCount != want {
				t.Fatalf("step %q count %d, want %d", got.Steps[i].Path, got.Steps[i].AssistCount, want)
			}
		}
	}
}
