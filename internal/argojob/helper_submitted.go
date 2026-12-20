package argojob

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

const patchOnlyHoldReason = "patch-only hold"

func (o *holdOwner) patchOnly() bool { return o.config.patchOnly }

func (o *holdOwner) applySubmission(ctx context.Context, c *assistpatch.Capture) error {
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return assistpatch.Refuse("hold has no delivered source")
	}
	if c == nil {
		return assistpatch.Refuse("invalid source patch")
	}
	if err := o.captureAuthority(); err != nil {
		return err
	}
	if o.captured {
		return assistpatch.Refuse("source already captured")
	}
	// The owner generation already fences requests. Until acceptCapture clears
	// this candidate, retries must preserve its original preimages and identity.
	if len(o.candidate.Changes) != 0 && (!sameCaptureChanges(o.candidate, *c) || !maps.Equal(o.candidate.Delivered, c.Delivered)) {
		return assistpatch.Refuse("pending source changed")
	}
	if err := assistpatch.CheckSubmittedRoot(o.runtime.submittedRoot); err != nil {
		return err
	}
	if err := o.quiesceSubmission(ctx); err != nil {
		return err
	}
	undo, err := o.submittedUndo(ctx, c)
	if err != nil {
		return err
	}
	started, err := assistpatch.ApplySubmitted(ctx, o.runtime.submittedRoot, *c)
	if started {
		o.keepUndo(undo)
		o.candidate = *c
		o.submissionComplete = err == nil
	}
	return err
}

// Quiesce authored descendants and active inspections before changing source.
// A pending submission still permits the following capture.
func (o *holdOwner) quiesceSubmission(ctx context.Context) error {
	if o.gitInspectionActive() {
		o.stopLocked()
		defer func() { o.closing = false; o.stopped = make(chan struct{}) }()
	}
	return o.quiesceAndRestore(ctx)
}

func (o *holdOwner) submittedValue(op string) (any, error) {
	if op == "rehydrate" {
		return nil, assistpatch.Refuse("patch-only hold: exec disabled")
	}
	if len(o.candidate.Changes) != 0 && !o.submissionComplete {
		return nil, assistpatch.Refuse("patch apply incomplete")
	}
	if op == "capture" {
		o.captured = true
	}
	return o.candidate, nil
}

func (o *holdOwner) submitRequest(ctx context.Context, r holdRequest, stream *holdStream) {
	ctx, cancel := context.WithDeadline(ctx, o.runtime.now().Add(min(o.remainingLocked(), 30*time.Second)))
	defer cancel()
	err := o.applySubmission(ctx, r.Submission)
	o.captureReply = &holdCaptureReply{generation: r.Generation, id: r.OperationID, digest: r.ManifestDigest, err: err}
	frame := holdFrame{Type: "exit", Generation: r.Generation, OperationID: r.OperationID}
	if err != nil {
		e := publicerr.Classify(err)
		frame.Type, frame.Refusal, frame.Reason, frame.Remedy = "refused", e.ID, e.Reason(), e.Remedy()
	}
	_ = stream.send(frame)
}

// Without capture authority only an unchanged tree can resume: refuse before
// the patch touches it rather than at the following capture.
func (o *holdOwner) captureAuthority() error {
	if o.patchOnly() {
		return nil
	}
	return o.manifestErr
}

// Patch-only holds keep a pending submission for its exact retry instead.
func (o *holdOwner) submittedUndo(ctx context.Context, c *assistpatch.Capture) (assistpatch.Undo, error) {
	if o.patchOnly() {
		return assistpatch.Undo{}, nil
	}
	return assistpatch.SubmittedUndo(ctx, o.runtime.submittedRoot, *c)
}

// keepUndo retains the first preimage of each path. A retry after a lost
// reply or an unsealed resume finds its paths already written.
func (o *holdOwner) keepUndo(u assistpatch.Undo) {
	if o.patchOnly() {
		return
	}
	if o.undo == nil {
		o.undo = &u
		return
	}
	for p, f := range u.Files {
		o.undo.Wrote[p] = u.Wrote[p]
		if _, ok := o.undo.Files[p]; ok {
			continue
		}
		o.undo.Files[p] = f
		if mode, ok := u.Modes[p]; ok {
			o.undo.Modes[p] = mode
		}
	}
	for _, dir := range u.Dirs {
		if !slices.Contains(o.undo.Dirs, dir) {
			o.undo.Dirs = append(o.undo.Dirs, dir)
		}
	}
	slices.SortFunc(o.undo.Dirs, func(a, b string) int { return len(b) - len(a) })
}

func sameCaptureChanges(a, b assistpatch.Capture) bool {
	return maps.EqualFunc(a.Changes, b.Changes, func(a, b assistpatch.Change) bool {
		return a.Before == b.Before && a.File.Stamp() == b.File.Stamp()
	})
}
