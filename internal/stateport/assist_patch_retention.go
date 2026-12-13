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
// A reserved fold without a resumed cycle does not extend source ownership.
func (r Run) RetainsAssistPatch(now time.Time) bool {
	terminal := r.Status == stepmodel.RunPassed || r.Status == stepmodel.RunFailed || r.Status == stepmodel.RunCancelled
	return terminal && r.Assistance.Count > 0 && r.Assistance.Patch.State == "sealed" && r.FinishedAt != nil && now.Before(r.FinishedAt.Add(AssistPatchRetention))
}
