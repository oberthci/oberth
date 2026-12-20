package argojob

import (
	"context"
	"maps"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (o *holdOwner) quiesce(ctx context.Context) error {
	if o.runtime.quiesce != nil {
		return o.runtime.quiesce(ctx)
	}
	return nil // In-process test runtimes do not own a container PID namespace.
}

func (o *holdOwner) quiesceAndRestore(ctx context.Context) error {
	if err := o.quiesce(ctx); err != nil {
		return err
	}
	return o.restoreStoppedInspections(ctx)
}

func (o *holdOwner) checkRerun(ctx context.Context) *holdFrame {
	ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
	defer cancel()
	if err := o.quiesceAndRestore(ctx); err != nil {
		return cleanupRefusal(err)
	}
	if refusal := o.checkInputs(ctx); refusal != nil {
		return refusal
	}
	if o.pendingRerun != nil && o.pendingRerun.FixSHA != "" {
		return o.activateHeldCommit(ctx, *o.pendingRerun)
	}
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return nil
	}
	if o.patchOnly() {
		return o.checkSubmittedRerun(ctx)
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
	if !sameCaptureChanges(o.candidate, current) {
		return sourceChangedRefusal(nil)
	}
	return nil
}

func cleanupRefusal(err error) *holdFrame {
	e := publicerr.Classify(err)
	if refusal := model.HoldGitInspectionError(e.ID); refusal != nil {
		return &holdFrame{Type: "refused", Refusal: e.ID, Reason: e.Reason(), Remedy: e.Remedy()}
	}
	return &holdFrame{Type: "refused", Refusal: "hold_processes_remain", Reason: e.Reason(), Detail: e.Detail, Remedy: e.Remedy()}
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

func (o *holdOwner) checkSubmittedRerun(ctx context.Context) *holdFrame {
	if len(o.candidate.Changes) != 0 && !o.submissionComplete {
		return sourceChangedRefusal(assistpatch.Refuse("patch apply incomplete"))
	}
	if err := assistpatch.CheckSubmittedRoot(o.runtime.submittedRoot); err != nil {
		return sourceChangedRefusal(err)
	}
	if err := assistpatch.CheckSubmitted(ctx, o.runtime.submittedRoot, o.candidate); err != nil {
		return sourceChangedRefusal(err)
	}
	return nil
}
