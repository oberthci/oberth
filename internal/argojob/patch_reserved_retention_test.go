package argojob

import (
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestReservedSealedCheckpointUsesFinishedRetention(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			f, dir, timer, _ := endedCheckpoint(t, status)
			r, err := f.runs.Run(t.Context(), f.binding.RunID)
			if err != nil {
				t.Fatal(err)
			}
			r.Assistance.Count = 0
			f.runs.SeedRun(r)
			f.e.config.Workflows = checkpointStartupNative("absent")
			if err := f.e.sweepCheckpoints(t.Context()); err != nil {
				t.Fatal(err)
			}
			assertCheckpointFiles(t, dir, 1, "reserved sealed checkpoint removed before expiry")
			f.e = newTestExecutor(t, f.e.config)
			assertEndedPatchReadable(t, f)
			timer.Step(24 * time.Hour)
			got, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
			if err == nil || publicerr.Classify(err).Reason() != stateport.AssistPatchExpired || got.Patch != "" {
				t.Fatal("reserved patch outlived retention", got, err)
			}
			assertEndedCheckpointSwept(t, f, dir)
		})
	}
}
