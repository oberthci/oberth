package stateport

import (
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// AssistPatchRetention is the saved patch's lifetime after a run ends.
const AssistPatchRetention = 24 * time.Hour

const (
	AssistPatchExpired     = "Saved patch has expired."
	AssistPatchSourceGone  = "Saved patch base commit is gone."
	AssistPatchUnavailable = "Saved patch is unavailable."
)

// RetainsAssistPatch is shared by checkpoint reads, sweeps and source custody.
// A sealed fold survives even when its resume was never dispatched.
func (r Run) RetainsAssistPatch(now time.Time) bool {
	terminal := r.Status == stepmodel.RunPassed || r.Status == stepmodel.RunFailed || r.Status == stepmodel.RunCancelled
	return terminal && r.Assistance.Patch.State == "sealed" && r.FinishedAt != nil && now.Before(r.FinishedAt.Add(AssistPatchRetention))
}
