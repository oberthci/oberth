package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewRunJSONTimingUnchanged(t *testing.T) {
	f := setup(t)
	r := f.seed("passed")
	r.Origin.WorkflowUID = "own"
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}})
	f.c.Timing = &timingReadFixture{value: stepmodel.NativeTiming{WorkflowUID: "own", Attempts: []stepmodel.NativeAttemptTiming{{Inconsistent: true, Containers: []stepmodel.NativeContainerTiming{{Inconsistent: true}}}}, Gaps: []stepmodel.NativeObservationGap{{Source: "pod"}}, Omitted: stepmodel.NativeOmissions{Attempts: 1}}}
	f.restart(t)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID, Helpers: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Detail string `json:"detail"`
		Steps  []struct {
			Detail string `json:"detail"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(wire.Detail, "Native timing") {
		t.Errorf("run JSON detail changed: %q", wire.Detail)
	}
	if len(wire.Steps) != 1 {
		t.Fatalf("run JSON step page changed: %d", len(wire.Steps))
	}
	if !strings.HasPrefix(wire.Steps[0].Detail, "Native timing (") {
		t.Errorf("step JSON detail starts with an empty line: %q", wire.Steps[0].Detail)
	}
	for _, want := range []string{"Native timing (observation coverage may be incomplete):", "Native attempt clocks are inconsistent; elapsed time is unknown.", "Native container clocks are inconsistent; elapsed time is unknown.", "Observation gaps remain unknown; cause intervals are observed lower bounds.", "Some native timing evidence was not retained within the per-run budget."} {
		if !strings.Contains(wire.Steps[0].Detail, want) {
			t.Errorf("step JSON detail lost released text %q", want)
		}
	}
}
