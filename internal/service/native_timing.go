package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) projectRunGetTiming(ctx context.Context, r stateport.Run, v *stepmodel.RunSummary, full bool) error {
	if s.c.Timing == nil {
		return nil
	}
	var paths []string
	var selected []*stepmodel.RunStep
	if full {
		var carried []string
		var plan nativebinding.ResumePlan
		if json.Unmarshal(r.Origin.ResumePlan, &plan) == nil {
			carried = plan.Carried
		}
		paths = make([]string, 0, len(v.Steps))
		selected = make([]*stepmodel.RunStep, 0, len(v.Steps))
		for i := range v.Steps {
			step := &v.Steps[i]
			if slices.Contains(carried, step.Path) {
				continue
			}
			paths = append(paths, step.Path)
			selected = append(selected, step)
		}
	}
	values, err := s.c.Timing.RunTiming(ctx, r.ID, paths)
	if err != nil {
		return err
	}
	uid := r.Origin.NativeUID()
	v.Timing = publicTiming(values.Workflow, uid)
	projectStepTiming(values.Steps, uid, selected)
	return nil
}

func publicTiming(value stepmodel.NativeTiming, uid string) *stepmodel.NativeTiming {
	if uid == "" || value.WorkflowUID != uid {
		return nil
	}
	value = value.Clone()
	value.WorkflowUID, value.Process, value.Sequence = "", "", 0
	for i := range value.Attempts {
		a := &value.Attempts[i]
		a.NodeID, a.NodeName, a.PodName, a.PodUID = "", "", "", ""
		a.AssignedNode, a.Evicted = "", false
		a.EvictionResource = ""
		if a.QueuedSource != "native_pending_observed" && a.QueuedSource != "pod_created_fallback" {
			a.QueuedSource, a.QueuedObserved = "", nil
		}
		for j := range a.Containers {
			c := &a.Containers[j]
			c.Name, c.CommandStarted = "", nil
			if c.CommandSource != "held_wrapper_receipt" {
				c.CommandStarted, c.CommandFinished, c.CommandSource = nil, nil, ""
			}
		}
	}
	value.Causes = publicCauses(value.Causes)
	value.Sources = slices.DeleteFunc(value.Sources, func(c stepmodel.NativeCoverage) bool { return !timingSource(c.Source) })
	for i := range value.Sources {
		value.Sources[i].Epoch, value.Sources[i].Sequence = 0, 0
	}
	value.Gaps = slices.DeleteFunc(value.Gaps, func(g stepmodel.NativeObservationGap) bool { return !timingSource(g.Source) })
	return &value
}

// publicCauses edits the caller's own copy.
// An ordinary start that is over stays in the record. An answer without container names cannot use it.
func publicCauses(causes []stepmodel.NativeCauseInterval) []stepmodel.NativeCauseInterval {
	causes = slices.DeleteFunc(causes, func(c stepmodel.NativeCauseInterval) bool {
		return c.Cause == "startup" && !c.Open || schedulingDescription(c.Cause) == "" || !timingSource(c.Source)
	})
	for i := range causes {
		causes[i].PodUID, causes[i].Details, causes[i].Epoch = "", nil, 0
		causes[i].NodeID, causes[i].Container = "", ""
	}
	return causes
}

func timingSource(source string) bool {
	return source == "workflow" || source == "pod" || source == "node"
}

func projectStepTiming(values map[string]stepmodel.NativeTiming, uid string, steps []*stepmodel.RunStep) {
	for _, step := range steps {
		value, ok := values[step.Path]
		if !ok {
			continue
		}
		step.Timing = publicTiming(value, uid)
		if step.Timing != nil {
			step.Detail = strings.TrimSpace(step.Detail + "\n" + timingDetail(*step.Timing))
		}
	}
}
