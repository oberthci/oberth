package service

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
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
			step.Detail = strings.TrimSpace(step.Detail + "\nPassed before patch. This check did not validate the patched source.")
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

// Resolve against the complete persisted step set, independently of public paging.
// This read does not promote failed or still-running steps to stale passes.
func (s *Service) patchPasses(ctx context.Context, r stateport.Run) (model.RunOrigin, error) {
	o := r.Origin
	if len(o.PrePatchInFlight) == 0 {
		return o, nil
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	if err != nil {
		return o, err
	}
	for _, step := range steps {
		if step.Status == stepmodel.StepPassed && slices.Contains(o.PrePatchInFlight, step.Path) && !slices.Contains(o.PassedBeforePatch, step.Path) {
			o.PassedBeforePatch = append(o.PassedBeforePatch, step.Path)
		}
	}
	return o, nil
}
