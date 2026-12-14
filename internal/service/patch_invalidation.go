package service

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const reasonPassedBeforePatch = apicontract.PatchUncheckedReason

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
	if len(o.PrePatchInFlight)+len(o.PassedBeforePatch) == 0 {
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
	latest, final, err := s.latestPatchCycles(ctx, r)
	if err != nil {
		return o, err
	}
	validated := func(path string) bool { return finalPatchValidated(r, final, latest[path], steps) }

	o.PassedBeforePatch = slices.DeleteFunc(slices.Clone(o.PassedBeforePatch), validated)
	o.PrePatchInFlight = slices.DeleteFunc(slices.Clone(o.PrePatchInFlight), validated)
	return o, nil
}

// Qualification uses complete cycle history, independent of public cycle pages.
func (s *Service) latestPatchCycles(ctx context.Context, r stateport.Run) (map[string]model.AssistCycle, model.AssistPatch, error) {
	latest := map[string]model.AssistCycle{}
	var after int64
	var final model.AssistPatch
	for {
		h, err := s.c.HoldStore.AssistHistory(ctx, r.ID, after, 200)
		if err != nil {
			return nil, final, err
		}
		if after == 0 {
			final = h.Patch
		}
		for _, c := range h.Cycles {
			if c.RunID != r.ID || c.NativeUID != r.Origin.NativeUID() {
				continue
			}
			if c.Sequence > latest[c.Step].Sequence {
				latest[c.Step] = c
			}
		}
		if len(h.Cycles) == 0 {
			return latest, final, nil
		}
		next := h.Cycles[len(h.Cycles)-1].Sequence
		if next >= h.LastSequence || next <= after {
			return latest, final, nil
		}
		after = next
	}
}

func finalPatchValidated(r stateport.Run, final model.AssistPatch, c model.AssistCycle, steps []stepmodel.RunStep) bool {
	if !cycleMatchesFinal(r, final, c) {
		return false
	}
	for _, step := range steps {
		if step.Path != c.Step || step.Status != stepmodel.StepPassed {
			continue
		}
		if n := len(step.Attempts); n > 0 && step.Attempts[n-1].NodeID != c.NodeID {
			return false
		}
		return true
	}
	return false
}

func cycleMatchesFinal(r stateport.Run, final model.AssistPatch, c model.AssistCycle) bool {
	if c.RunID != r.ID || c.NativeUID != r.Origin.NativeUID() || c.Outcome != "passed" || c.Patch.State != "sealed" || final.State != "sealed" || final.Digest == "" || c.Patch.Digest != final.Digest {
		return false
	}
	return true
}
