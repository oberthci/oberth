package argojob

import (
	"context"
	"maps"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func (o *holdOwner) quiesce(ctx context.Context) error {
	if o.runtime.quiesce != nil {
		return o.runtime.quiesce(ctx)
	}
	return nil // In-process test runtimes do not own a container PID namespace.
}

func (o *holdOwner) checkRerun(ctx context.Context) *holdFrame {
	ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
	defer cancel()
	if err := o.quiesce(ctx); err != nil {
		return &holdFrame{Type: "refused", Refusal: "hold_processes_remain", Reason: "hold processes remain"}
	}
	if refusal := o.checkInputs(ctx); refusal != nil {
		return refusal
	}
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return nil
	}
	if !o.captured {
		return &holdFrame{Type: "refused", Refusal: "hold_source_unsealed", Reason: "source capture required"}
	}
	if o.manifestErr != nil {
		current, err := assistpatch.SnapshotRoot(ctx, o.sourceRoot())
		if err != nil || !maps.Equal(o.snapshot, current) {
			return sourceChangedRefusal()
		}
		return nil
	}
	// CollectSource uses the existing snapshot/stamps and the captured source
	// policy, including tracked output exceptions. Compare the entire delta so
	// edits to previously unchanged files, modes and deletions are all checked.
	value, err := o.patchValue(ctx, "preview")
	if err != nil {
		return sourceChangedRefusal()
	}
	current := value.(assistpatch.Capture)
	if !maps.EqualFunc(o.candidate.Changes, current.Changes, func(a, b assistpatch.Change) bool { return a.Before == b.Before && a.File.Stamp() == b.File.Stamp() }) {
		return sourceChangedRefusal()
	}
	return nil
}

func sourceChangedRefusal() *holdFrame {
	return &holdFrame{Type: "refused", Refusal: "hold_source_changed", Reason: "captured source changed"}
}
