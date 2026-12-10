package argojob

import (
	"context"
	"maps"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (o *holdOwner) quiesce(ctx context.Context) error {
	if o.runtime.quiesce == nil {
		return nil // In-process test runtimes do not own a container PID namespace.
	}
	// Retry inspection, never dispatch. All attempts share the cleanup budget.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for attempt := 1; ; attempt++ {
		err := o.runtime.quiesce(ctx)
		if err == nil || publicerr.Classify(err).Reason() != "hold scan unavailable; retry resume" || attempt == 3 || ctx.Err() != nil {
			return err
		}
		if !waitHoldRecovery(ctx, 500*time.Millisecond) {
			return err
		}
	}
}

func (o *holdOwner) checkRerun(ctx context.Context) *holdFrame {
	ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
	defer cancel()
	if err := o.quiesce(ctx); err != nil {
		e := publicerr.Classify(err)
		return &holdFrame{Type: "refused", Refusal: "hold_processes_remain", Reason: e.Reason(), Detail: e.Detail, Remedy: e.Remedy()}
	}
	if refusal := o.checkInputs(ctx); refusal != nil {
		return refusal
	}
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return nil
	}
	if err := o.gitIndex.Restore(ctx, o.sourceRoot()); err != nil {
		return sourceChangedRefusal(err)
	}
	if !o.captured {
		return &holdFrame{Type: "refused", Refusal: "hold_source_unsealed", Reason: "source capture required"}
	}
	if o.manifestErr != nil {
		return o.checkUnchangedRerun(ctx)
	}
	// CollectSource uses the existing snapshot/stamps and the captured source
	// policy, including tracked output exceptions. Compare the entire delta so
	// edits to previously unchanged files, modes and deletions are all checked.
	value, err := o.patchValue(ctx, "preview")
	if err != nil {
		return sourceChangedRefusal(err)
	}
	current := value.(assistpatch.Capture)
	if !maps.EqualFunc(o.candidate.Changes, current.Changes, func(a, b assistpatch.Change) bool { return a.Before == b.Before && a.File.Stamp() == b.File.Stamp() }) {
		return sourceChangedRefusal(nil)
	}
	return nil
}

func (o *holdOwner) checkUnchangedRerun(ctx context.Context) *holdFrame {
	current, err := assistpatch.SnapshotRoot(ctx, o.sourceRoot())
	if err == nil && o.snapshot[".git"] != current[".git"] {
		return sourceChangedRefusal(assistpatch.Refuse(assistpatch.GitMetadataReason))
	}
	if err != nil || !maps.Equal(o.snapshot, current) {
		return sourceChangedRefusal(nil)
	}
	return nil
}

func sourceChangedRefusal(err error) *holdFrame {
	reason := "captured source changed"
	if err != nil && publicerr.Classify(err).Reason() == assistpatch.GitMetadataReason {
		reason = assistpatch.GitMetadataReason
	}
	return &holdFrame{Type: "refused", Refusal: "hold_source_changed", Reason: reason}
}
