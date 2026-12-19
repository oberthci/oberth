package service

import (
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// A run its held step ended (#2618) shows the hold end's words on the run, in
// the list and in its finished event, not an empty reason.
func TestHeldRunEndReasonsAreShown(t *testing.T) {
	for _, reason := range []string{stepmodel.ReasonHoldReleased, stepmodel.ReasonHoldExpired, stepmodel.ReasonResumedFailed, stepmodel.ReasonHoldUnfixed} {
		if got := diagnosticReason(reason, nil); got != reason {
			t.Errorf("run reason %q shown as %q", reason, got)
		}
		if got := nativeEventReason(reason); got != reason {
			t.Errorf("event reason %q shown as %q", reason, got)
		}
	}
}
