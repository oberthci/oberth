package store

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingBindingsRejectIndependently(t *testing.T) {
	for _, field := range []string{"workflow-uid", "step-uid", "sequence"} {
		t.Run(field, func(t *testing.T) {
			s := testStore(t)
			r := timingRun(t, s, "binding")
			v := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "process", Sequence: 1}
			b := stateport.NativeTimingBatch{RunID: r.ID, Workflow: v, Steps: map[string]stepmodel.NativeTiming{"build": v}}
			requireOK(t, s.SaveNativeTiming(t.Context(), b))
			before, err := s.NativeTiming(t.Context(), r.ID, []string{"build"})
			requireOK(t, err)
			workflow, err := s.WorkflowTiming(t.Context(), r.ID)
			requireOK(t, err)
			b.Workflow.Sequence = 2
			v.Sequence = 2
			switch field {
			case "workflow-uid":
				b.Workflow.WorkflowUID = "foreign"
			case "step-uid":
				v.WorkflowUID = "foreign"
			case "sequence":
				v.Sequence = 3
			}
			b.Steps["build"] = v
			if err := s.SaveNativeTiming(t.Context(), b); err == nil {
				t.Fatal("invalid binding accepted", field)
			}
			after, err := s.NativeTiming(t.Context(), r.ID, []string{"build"})
			requireOK(t, err)
			last, err := s.WorkflowTiming(t.Context(), r.ID)
			requireOK(t, err)
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(workflow, last) {
				t.Fatal("rejected binding overwrote receipt", field)
			}
		})
	}
}
