package argojob

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"time"
)

// Recovery joins positive milestones only within the same native attempt.
// Pod replacement and container restart identities remain separate.
func mergeTimingAttempts(old, current []stepmodel.NativeAttemptTiming) []stepmodel.NativeAttemptTiming {
	for _, next := range current {
		index := slices.IndexFunc(old, func(a stepmodel.NativeAttemptTiming) bool {
			return a.NodeID != "" && a.NodeID == next.NodeID && a.PodUID == next.PodUID
		})
		if index < 0 {
			old = append(old, next)
			continue
		}
		a := &old[index]
		if next.AssignedNode != "" {
			a.AssignedNode = next.AssignedNode
		}
		a.Evicted = a.Evicted || next.Evicted
		if next.EvictionResource != "" {
			a.EvictionResource = next.EvictionResource
		}
		if a.QueuedObserved == nil {
			a.QueuedObserved = next.QueuedObserved
			a.QueuedSource = next.QueuedSource
		}
		a.PodCreated = retainedTimingEndpoint(a.PodCreated, next.PodCreated)
		a.PodScheduled = retainedTimingEndpoint(a.PodScheduled, next.PodScheduled)
		a.ControllerStarted = retainedTimingEndpoint(a.ControllerStarted, next.ControllerStarted)
		a.ControllerFinished = retainedTimingEndpoint(a.ControllerFinished, next.ControllerFinished)
		a.Containers = mergeTimingContainers(a.Containers, next.Containers)
		a.Inconsistent = a.Inconsistent || next.Inconsistent
		a.Inconsistent = a.Inconsistent || reversedTiming(a.ControllerStarted, a.ControllerFinished) || reversedTiming(a.PodCreated, a.PodScheduled)
	}
	return old
}

func retainedTimingEndpoint(old, current *time.Time) *time.Time {
	if current != nil {
		return new(*current)
	}
	return old
}

func mergeTimingContainers(old, current []stepmodel.NativeContainerTiming) []stepmodel.NativeContainerTiming {
	for _, next := range current {
		index := slices.IndexFunc(old, func(c stepmodel.NativeContainerTiming) bool { return c.Name == next.Name && c.Restart == next.Restart })
		if index < 0 {
			old = append(old, next)
			continue
		}
		c := &old[index]
		if next.CPU != nil {
			c.CPU = new(*next.CPU)
		}
		c.Started = retainedTimingEndpoint(c.Started, next.Started)
		c.Finished = retainedTimingEndpoint(c.Finished, next.Finished)
		c.CommandStarted = retainedTimingEndpoint(c.CommandStarted, next.CommandStarted)
		c.CommandFinished = retainedTimingEndpoint(c.CommandFinished, next.CommandFinished)
		if next.CommandSource != "" {
			c.CommandSource = next.CommandSource
		}
		c.Inconsistent = c.Inconsistent || next.Inconsistent
		c.Inconsistent = c.Inconsistent || reversedTiming(c.Started, c.Finished)
	}
	return old
}

func reversedTiming(start, finish *time.Time) bool {
	return start != nil && finish != nil && finish.Before(*start)
}

// A callback can precede recovery I/O. Its gaps and milestones belong to the
// accepted prefix, even when the previous process has retained rows to load.
func mergeTimingRecovery(old, current stepmodel.NativeTiming) stepmodel.NativeTiming {
	old.Attempts = mergeTimingAttempts(old.Attempts, current.Attempts)
	old.Causes = append(old.Causes, current.Causes...)
	old.Cutoff = retainedTimingEndpoint(old.Cutoff, current.Cutoff)
	old.Omitted = combinedTimingOmissions(old.Omitted, current.Omitted)
	for _, source := range current.Sources {
		closeRecoveredGaps(&old, &source)
		index := slices.IndexFunc(old.Sources, func(c stepmodel.NativeCoverage) bool { return c.Source == source.Source })
		if index < 0 {
			old.Sources = append(old.Sources, source)
		} else {
			old.Sources[index] = source
		}
	}
	old.Gaps = append(old.Gaps, current.Gaps...)
	return old
}

func closeRecoveredGaps(value *stepmodel.NativeTiming, source *stepmodel.NativeCoverage) {
	if source.LastTrusted == nil {
		return
	}
	for i := range value.Gaps {
		gap := &value.Gaps[i]
		if gap.Source != source.Source || gap.Until != nil {
			continue
		}
		if gap.From != nil && source.LastTrusted.Before(*gap.From) {
			source.Unknown, source.Healthy = true, false
			continue
		}
		gap.Until = new(*source.LastTrusted)
	}
}

func combinedTimingOmissions(a, b stepmodel.NativeOmissions) stepmodel.NativeOmissions {
	return stepmodel.NativeOmissions{Keys: a.Keys + b.Keys, Attempts: a.Attempts + b.Attempts, Containers: a.Containers + b.Containers, Causes: a.Causes + b.Causes, Gaps: a.Gaps + b.Gaps, Details: a.Details + b.Details, Identities: a.Identities + b.Identities}
}
