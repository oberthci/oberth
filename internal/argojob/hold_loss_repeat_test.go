package argojob_test

import (
	"slices"
	"testing"
	"time"

	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Each later look reads the same receipt, which names no loss.
func TestNamedHoldLossStaysOneFact(t *testing.T) {
	f := openNativeLossFixture(t, true)
	f.end(t, "exit 137 without a signal")
	n := f.workflow.Status.Nodes[f.workflow.Name]
	f.receipt(&n, "", "")
	f.workflow.Status.Nodes[n.ID] = n
	f.terminate(1, "Error")
	f.observer.ProcessForTest(t.Context(), f.workflow.Name)
	f.config.Cache.(*nativefake.Cache).PodObjects, f.config.Pods.(*nativefake.Pods).Object = nil, nil
	for look := range 4 {
		f.now = f.now.Add(time.Minute)
		if look == 3 {
			f.observer = f.recover(t, f.service(t))
		}
		f.observer.ProcessForTest(t.Context(), f.workflow.Name)
		f.assertOneNamedLoss(t, look)
	}
}

func (f *nativeLossFixture) assertOneNamedLoss(t *testing.T, look int) {
	t.Helper()
	steps, err := f.db.Steps(t.Context(), f.id)
	compositionOK(t, err)
	if len(steps) != 1 || steps[0].Detail != "command exited with code 1\nhold ended: pod gone" {
		t.Fatalf("look %d: step evidence = %+v", look, steps)
	}
	r, err := f.db.Run(t.Context(), f.id)
	compositionOK(t, err)
	for _, d := range []*stepmodel.NativeDiagnostic{steps[0].Diagnostic, r.Diagnostic} {
		if ends := holdEndReasons(d); !slices.Equal(ends, []string{stepmodel.HoldLossPodGone}) {
			t.Fatalf("look %d: hold facts = %q", look, ends)
		}
	}
}

func holdEndReasons(d *stepmodel.NativeDiagnostic) []string {
	var out []string
	if d != nil {
		for _, fact := range d.FailureFacts {
			if fact.IsHoldEnding() {
				out = append(out, fact.Reason)
			}
		}
	}
	return out
}
