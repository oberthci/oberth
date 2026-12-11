package argojob

import (
	"context"
	"maps"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

const patchOnlyHoldReason = "patch-only hold"

func (o *holdOwner) patchOnly() bool { return o.config.patchOnly }

func (o *holdOwner) applySubmission(ctx context.Context, c *assistpatch.Capture) error {
	if !o.patchOnly() {
		return assistpatch.Refuse("patch requires a patch-only hold")
	}
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return assistpatch.Refuse("hold has no delivered source")
	}
	if c == nil {
		return assistpatch.Refuse("invalid source patch")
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
	// Quiesce authored descendants before changing source. The transport process
	// may be killed; a later capture returns only this submitted candidate.
	if err := o.quiesce(ctx); err != nil {
		return err
	}
	started, err := assistpatch.ApplySubmitted(ctx, o.runtime.submittedRoot, *c)
	if started {
		o.candidate = *c
		o.submissionComplete = err == nil
	}
	return err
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
		frame.Type, frame.Reason = "refused", publicerr.Classify(err).Reason()
	}
	_ = stream.send(frame)
}

func sameCaptureChanges(a, b assistpatch.Capture) bool {
	return maps.EqualFunc(a.Changes, b.Changes, func(a, b assistpatch.Change) bool {
		return a.Before == b.Before && a.File.Stamp() == b.File.Stamp()
	})
}
