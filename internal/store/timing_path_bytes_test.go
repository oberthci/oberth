package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNativeTimingPathsKeepExactBytes(t *testing.T) {
	s := testStore(t)
	r := timingRun(t, s, "path-bytes")
	path := string([]byte{0xff})
	other := "\ufffd"
	value := stepmodel.NativeTiming{WorkflowUID: r.Origin.NativeUID(), Process: "p", Sequence: 2}
	older := value
	older.Sequence = 1
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{path: value, other: older}}))
	page, err := s.RunTiming(t.Context(), r.ID, []string{path})
	requireOK(t, err)
	if len(page.Steps) != 1 || page.Steps[path].Sequence != 2 {
		t.Fatal("page changed selected path bytes", page.Steps)
	}
	requireOK(t, s.SaveNativeTiming(t.Context(), stateport.NativeTimingBatch{RunID: r.ID, Workflow: value, Steps: map[string]stepmodel.NativeTiming{path: older}}))
	page, err = s.RunTiming(t.Context(), r.ID, []string{path, other})
	requireOK(t, err)
	if len(page.Steps) != 2 || page.Steps[path].Sequence != 2 || page.Steps[other].Sequence != 1 {
		t.Fatal("snapshot aliased path identities", page.Steps)
	}
}
