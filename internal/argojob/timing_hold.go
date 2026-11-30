package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (e *Executor) timingHold(ctx context.Context, tracking *tracking, hold model.LiveHold) {
	if e.config.Timing == nil || hold.AvailabilityUnknown || hold.HeldSince.IsZero() {
		return
	}
	r := e.timings
	r.mu.Lock()
	owner := r.owners[tracking.binding.Workflow.Name]
	if owner == nil || owner.owner != e || owner.binding.RunID != hold.RunID || !owner.accepts() {
		r.mu.Unlock()
		return
	}
	value := owner.steps[hold.Step].Clone()
	if recordTimingHold(&value, hold) {
		owner.workflow.Sequence++
		value.Sequence = owner.workflow.Sequence
		owner.setRow(hold.Step, stateport.BoundNativeTiming(value, hold.Step))
		owner.dirty[hold.Step], owner.changed = true, true
	}

	r.mu.Unlock()
	if err := e.flushTiming(ctx, tracking, true); err != nil {
		e.logError(ctx, hold.RunID, err)
	}
}

func recordTimingHold(value *stepmodel.NativeTiming, hold model.LiveHold) bool {
	for i := range value.Attempts {
		a := &value.Attempts[i]
		if a.NodeID != hold.NodeID || a.PodUID != hold.PodUID {
			continue
		}
		latest := heldTimingContainer(*a)
		if latest < 0 {
			continue
		}
		if old := a.Containers[latest].CommandFinished; old != nil && old.Equal(hold.HeldSince) && a.Containers[latest].CommandSource == "held_wrapper_receipt" {
			return false
		}
		a.Containers[latest].CommandFinished = new(hold.HeldSince)
		a.Containers[latest].CommandSource = "held_wrapper_receipt"
		return true
	}
	return false
}
func heldTimingContainer(a stepmodel.NativeAttemptTiming) int {
	latest := -1
	for i, c := range a.Containers {
		if c.Name == "main" && (latest < 0 || c.Restart > a.Containers[latest].Restart) {
			latest = i
		}
	}
	return latest
}
