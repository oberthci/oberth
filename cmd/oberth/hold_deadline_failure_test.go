package main

import (
	"strings"
	"testing"
	"time"

	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldDeadlineFailureCLIRealStore(t *testing.T) {
	t.Parallel()
	f := newHeldStatusFixture(t)
	f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses = nil
	step := stepmodel.RunStep{Path: f.run.Admission.Plan.Entries[0].Path, Status: stepmodel.StepFailed, DisplayReason: "step timed out", FailureClass: stepmodel.FailureDeadline, StartedAt: new(f.owner.c.clock.Now().Add(-time.Minute))}
	if err := f.owner.c.store.SaveProgress(t.Context(), f.run.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{{"run", "hold", "list", f.run.ID}, {"run", "hold", "stats", "--since", "7d", "--detail"}} {
		for _, asJSON := range []bool{false, true} {
			args := append([]string(nil), command...)
			if asJSON {
				args = append(args, "--json")
			}
			app, out, diagnostic := fixture(t, f.svc.Bindings())
			if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), "step timed out") {
				t.Fatal("CLI lost the persisted deadline reason", args, code, out.String(), diagnostic.String())
			}
		}
	}
}
