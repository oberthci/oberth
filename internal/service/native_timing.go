package service

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) readTiming(ctx context.Context, r *stateport.Run) (stateport.NativeTimingBatch, error) {
	if s.c.Timing == nil {
		return stateport.NativeTimingBatch{}, nil
	}
	paths := make([]string, 0, len(r.Steps))
	for _, step := range r.Steps {
		paths = append(paths, step.Path)
	}
	return s.c.Timing.RunTiming(ctx, r.ID, paths)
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
		return schedulingDescription(c.Cause) == "" || !timingSource(c.Source)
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

func projectTiming(values stateport.NativeTimingBatch, uid string, v *stepmodel.RunSummary) {
	v.Timing = publicTiming(values.Workflow, uid)
	timings := []*stepmodel.NativeTiming{v.Timing}
	for i := range v.Steps {
		value, ok := values.Steps[v.Steps[i].Path]
		if !ok {
			continue
		}
		v.Steps[i].Timing = publicTiming(value, uid)
		if v.Steps[i].Timing != nil {
			v.Steps[i].Detail += "\n" + timingDetail(*v.Steps[i].Timing)
			timings = append(timings, v.Steps[i].Timing)
		}
	}
	var caveats []string
	for _, timing := range timings {
		if timing == nil {
			continue
		}
		for _, line := range timingCaveats(*timing) {
			if !slices.Contains(caveats, line) {
				caveats = append(caveats, line)
			}
		}
	}
	if len(caveats) > 0 {
		v.Detail = strings.TrimSpace(v.Detail + "\n" + strings.Join(caveats, "\n"))
	}
}
