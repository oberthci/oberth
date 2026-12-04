package service

import (
	"slices"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const reasonPassedBeforePatch = "passed before patch; not predictive"

// The qualification is durable run metadata, independent of both native
// progress writes and the requested step/cycle page. Native verdicts stay intact.
func qualifyPatchPasses(v *stepmodel.RunSummary, o model.RunOrigin) {
	if len(o.PassedBeforePatch) == 0 {
		return
	}
	v.PassedBeforePatch = slices.Clone(o.PassedBeforePatch)
	for i := range v.Steps {
		step := &v.Steps[i]
		if step.Status == stepmodel.StepPassed && slices.Contains(o.PassedBeforePatch, step.Path) {
			step.DisplayReason = "passed before patch"
		}
	}
	var labels []string
	for _, path := range o.PassedBeforePatch {
		labels = append(labels, strconv.Quote(path))
	}
	v.Detail = strings.TrimSpace(v.Detail + "\nSteps passed before patch: " + strings.Join(labels, ", ") + ". This assisted result does not predict these checks on the patched source. Request a fresh unassisted run.")
	if v.Status == stepmodel.RunPassed {
		v.DisplayReason = reasonPassedBeforePatch
	}
}
