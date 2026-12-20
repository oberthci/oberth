package argojob

import (
	"maps"
	"slices"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (t *timingOwner) health(event argowatch.NativeObservation) {
	for _, source := range t.workflow.Sources {
		if source.Source == event.Source && (event.Epoch < source.Epoch || event.Sequence <= source.Sequence) {
			return
		}
	}
	t.invalidateNodeInput(event)
	for uid, p := range t.pendingPods {
		if event.Source != "pod" {
			continue
		}
		p.value = stateport.BoundNativeTiming(timingHealth(p.value, event, false), uid)
		if len(p.value.Attempts) != 1 {
			delete(t.pendingPods, uid)
			t.workflow.Omitted.Attempts++
		} else {
			t.pendingPods[uid] = p
		}
	}
	t.workflow = timingHealth(t.workflow, event, false)
	t.workflow.Sequence++
	t.changed = true
	for key, value := range t.steps {
		if event.Source == "node" && !nodeTimingRelevant(value) {
			continue
		}
		value = timingHealth(value, event, false)
		value.Sequence = t.workflow.Sequence
		t.setRow(key, stateport.BoundNativeTiming(value, key))
		t.dirty[key] = true
	}
	t.workflow = stateport.BoundNativeTiming(t.workflow, "")
}

func timingHealth(value stepmodel.NativeTiming, event argowatch.NativeObservation, reobserved bool) stepmodel.NativeTiming {
	index := slices.IndexFunc(value.Sources, func(c stepmodel.NativeCoverage) bool { return c.Source == event.Source })
	if index < 0 {
		value.Sources = append(value.Sources, stepmodel.NativeCoverage{Source: event.Source, Epoch: event.Epoch, Unknown: true})
		index = len(value.Sources) - 1
		if !event.Healthy {
			// The watch broke before it delivered anything for this run.
			value.Gaps = append(value.Gaps, stepmodel.NativeObservationGap{Source: event.Source})
		}
	}
	c := &value.Sources[index]
	if event.Epoch < c.Epoch || event.Sequence <= c.Sequence {
		return value
	}
	c.Sequence = event.Sequence
	if !event.Healthy || event.Deleted {
		breakTimingSource(&value, c, event.Source)
		c.Healthy, c.Unknown, c.Epoch = false, true, event.Epoch
		value.Incomplete = true
		return value
	}
	if reobserved {
		for i := range value.Gaps {
			if value.Gaps[i].Source == event.Source && value.Gaps[i].Until == nil {
				value.Gaps[i].Until = new(event.At)
			}
		}
		c.Healthy, c.Unknown, c.Epoch, c.LastTrusted = event.Synced, !event.Synced, event.Epoch, new(event.At)
	}
	return value
}

func (t *timingOwner) restore(old stepmodel.NativeTiming, steps map[string]stepmodel.NativeTiming) {
	if old.WorkflowUID != t.binding.Workflow.UID || old.Process == "" || old.Process == t.workflow.Process {
		return
	}
	process := t.workflow.Process
	sequence := t.workflow.Sequence + 1
	omitted := t.restoreRows(steps, process, sequence)
	old = restartTiming(old, process)
	old = mergeTimingRecovery(old, t.workflow)
	old.Omitted.Keys += omitted
	for _, uid := range slices.Sorted(maps.Keys(t.pendingPods)) {
		if len(t.steps)+len(t.pendingPods) <= stateport.NativeTimingKeys {
			break
		}
		delete(t.pendingPods, uid)
		old.Omitted.Attempts++
	}
	old.Sequence = sequence
	t.workflow = stateport.BoundNativeTiming(old, "")
	t.changed = true
}

func (t *timingOwner) restoreRows(steps map[string]stepmodel.NativeTiming, process string, sequence uint64) uint64 {
	current := t.steps
	t.owner.timings.removeNodeOwner(t)
	t.steps, t.dirty = map[string]stepmodel.NativeTiming{}, map[string]bool{}
	var omitted uint64
	for _, key := range slices.Sorted(maps.Keys(steps)) {
		value := steps[key]
		if value.WorkflowUID != t.binding.Workflow.UID || len(key) > 512 {
			continue
		}
		if len(t.steps) >= stateport.NativeTimingKeys {
			omitted++
			continue
		}
		value = restartTiming(value, process)
		if next, exists := current[key]; exists {
			value = mergeTimingRecovery(value, next)
		}
		value.Sequence = sequence
		t.setRow(key, stateport.BoundNativeTiming(value, key))
		t.dirty[key] = true
	}
	return omitted + t.restoreNewRows(current)
}

func (t *timingOwner) restoreNewRows(current map[string]stepmodel.NativeTiming) uint64 {
	var omitted uint64
	for _, key := range slices.Sorted(maps.Keys(current)) {
		if _, retained := t.steps[key]; retained {
			continue
		}
		if len(t.steps) >= stateport.NativeTimingKeys {
			omitted++
			continue
		}
		t.setRow(key, current[key])
		t.dirty[key] = true
	}
	return omitted
}

func restartTiming(value stepmodel.NativeTiming, process string) stepmodel.NativeTiming {
	value.Process, value.Incomplete = process, true
	value.Sequence = 1
	for i := range value.Causes {
		value.Causes[i].Open = false
	}
	for i := range value.Sources {
		c := &value.Sources[i]
		value.Gaps = append(value.Gaps, stepmodel.NativeObservationGap{Source: c.Source, From: c.LastTrusted})
		c.Healthy, c.Unknown, c.Sequence, c.Epoch = false, true, 0, 0
	}
	return value
}

func breakTimingSource(value *stepmodel.NativeTiming, c *stepmodel.NativeCoverage, source string) {
	if c.Healthy {
		value.Gaps = append(value.Gaps, stepmodel.NativeObservationGap{Source: source, From: c.LastTrusted})
	}
	for i := range value.Causes {
		if value.Causes[i].Source == source {
			value.Causes[i].Open = false
		}
	}
}
