package service

import (
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func timingDetail(value stepmodel.NativeTiming) string {
	lines := []string{"Native timing:"}
	for _, a := range value.Attempts {
		queued := "queued observed"
		if a.QueuedSource == "pod_created_fallback" {
			queued = "queued fallback from Pod creation"
		}
		lines = append(lines, timingEndpoint(queued, a.QueuedObserved), timingEndpoint("Pod created", a.PodCreated), timingEndpoint("Pod scheduled", a.PodScheduled))
		lines = append(lines, timingEndpoint("controller node started", a.ControllerStarted), timingEndpoint("controller node finished", a.ControllerFinished))
		if a.Inconsistent {
			lines = append(lines, "attempt clocks: inconsistent")
		}
		for _, c := range a.Containers {
			lines = append(lines, containerTimingDetail(c)...)
		}
	}
	if len(value.Gaps) > 0 || value.Omitted.Gaps > 0 {
		lines = append(lines, "observation gaps: unknown")
	}
	if value.Omitted != (stepmodel.NativeOmissions{}) {
		lines = append(lines, "timing evidence: omitted")
	}
	return strings.Join(lines, "\n")
}

func timingEndpoint(label string, value *time.Time) string {
	if value == nil {
		return label + ": unknown"
	}
	return label + ": " + value.UTC().Format(time.RFC3339)
}

func containerTimingDetail(value stepmodel.NativeContainerTiming) []string {
	lines := []string{timingEndpoint("container lifetime started", value.Started), timingEndpoint("container lifetime finished", value.Finished), timingEndpoint("command started", value.CommandStarted), timingEndpoint("command finished", value.CommandFinished)}
	if value.Inconsistent {
		lines = append(lines, "container clocks: inconsistent")
	}
	return lines
}

func timingCaveats(value stepmodel.NativeTiming) []string {
	lines := []string{"Native timing observation coverage may be incomplete."}
	attemptClocks, containerClocks := false, false
	for _, a := range value.Attempts {
		attemptClocks = attemptClocks || a.Inconsistent
		for _, c := range a.Containers {
			containerClocks = containerClocks || c.Inconsistent
		}
	}
	if attemptClocks {
		lines = append(lines, "Native attempt clocks are inconsistent; elapsed time is unknown.")
	}
	if containerClocks {
		lines = append(lines, "Native container clocks are inconsistent; elapsed time is unknown.")
	}
	if len(value.Gaps) > 0 || value.Omitted.Gaps > 0 {
		lines = append(lines, "Observation gaps remain unknown; cause intervals are observed lower bounds.")
	}
	if value.Omitted != (stepmodel.NativeOmissions{}) {
		lines = append(lines, "Some native timing evidence was not retained within the per-run budget.")
	}
	return lines
}
