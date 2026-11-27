package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) readStepTiming(ctx context.Context, r *stateport.Run) error {
	if s.c.Timing == nil {
		return nil
	}
	paths := make([]string, 0, len(r.Steps))
	for _, step := range r.Steps {
		paths = append(paths, step.Path)
	}
	values, err := s.c.Timing.NativeTiming(ctx, r.ID, paths)
	if err != nil {
		return err
	}
	for i := range r.Steps {
		if value, ok := values[r.Steps[i].Path]; ok {
			r.Steps[i].Timing = &value
		}
	}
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
	value.Causes = slices.DeleteFunc(value.Causes, func(c stepmodel.NativeCauseInterval) bool {
		return schedulingDescription(c.Cause).detail == "" || !timingSource(c.Source)
	})
	for i := range value.Causes {
		value.Causes[i].PodUID, value.Causes[i].Details, value.Causes[i].Epoch = "", nil, 0
		value.Causes[i].NodeID, value.Causes[i].Container = "", ""
	}
	value.Sources = slices.DeleteFunc(value.Sources, func(c stepmodel.NativeCoverage) bool { return !timingSource(c.Source) })
	for i := range value.Sources {
		value.Sources[i].Epoch, value.Sources[i].Sequence = 0, 0
	}
	value.Gaps = slices.DeleteFunc(value.Gaps, func(g stepmodel.NativeObservationGap) bool { return !timingSource(g.Source) })
	return &value
}

func timingSource(source string) bool {
	return source == "workflow" || source == "pod" || source == "node"
}

func (s *Service) readWorkflowTiming(ctx context.Context, run stateport.Run, v *stepmodel.RunSummary) error {
	if s.c.Timing == nil {
		return nil
	}
	value, err := s.c.Timing.WorkflowTiming(ctx, run.ID)
	if err != nil {
		return err
	}
	v.Timing = publicTiming(value, run.Origin.NativeUID())
	for i := range v.Steps {
		if run.Steps[i].Timing != nil {
			v.Steps[i].Timing = publicTiming(*run.Steps[i].Timing, run.Origin.NativeUID())
		}
	}
	for i := range v.Steps {
		if v.Steps[i].Timing != nil {
			v.Steps[i].Detail += "\n" + timingDetail(*v.Steps[i].Timing)
		}
	}
	return nil
}
