package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func patchOnlyStep(r stateport.Run, step string) bool {
	for _, e := range r.Admission.Plan.Entries {
		if e.Path == step {
			return e.HoldPatchOnly != ""
		}
	}
	return false
}

func (e *Executor) submitHeldPatch(ctx context.Context, q HoldResumeRequest, r stateport.Run, s assistpatch.State) error {
	if q.Patch == "" {
		return nil
	}
	c, err := e.captureSubmission(ctx, q, r, s)
	if err != nil {
		return err
	}
	if err = e.applyHeldPatch(ctx, q.Hold, c); err != nil {
		// A refused or interrupted apply leaves no write behind.
		e.revertHeldPatch(ctx, q, r)
	}
	return err
}

// releaseHeldCapture ends a refused capture. Before the seal's durable writes
// the submitted patch is reverted; after them a retry must still find it.
func (e *Executor) releaseHeldCapture(ctx context.Context, q HoldResumeRequest, r stateport.Run, revert bool) {
	if revert {
		e.revertHeldPatch(ctx, q, r)
		return
	}
	_ = e.patchRPC(ctx, q.Hold, "unseal", nil)
}

// revertHeldPatch restores the held tree after a refusal that sealed nothing.
// Patch-only holds keep their pending submission for the same-patch retry.
func (e *Executor) revertHeldPatch(ctx context.Context, q HoldResumeRequest, r stateport.Run) {
	op := "revert"
	if q.Patch == "" || patchOnlyStep(r, q.Hold.Step) {
		op = "unseal"
	}
	_ = e.patchRPC(ctx, q.Hold, op, nil)
}

// captureSubmission uses only the delivered source and durable prior overlay.
func (e *Executor) captureSubmission(ctx context.Context, q HoldResumeRequest, r stateport.Run, s assistpatch.State) (assistpatch.Capture, error) {
	submission, err := assistpatch.ParseSubmission(ctx, q.Patch)
	if err != nil {
		return assistpatch.Capture{}, err
	}
	wanted := patchPaths(s.Overlay)
	for _, p := range submission.Paths {
		wanted[p] = true
	}
	b, ok := mainBinding(r)
	if !ok {
		return assistpatch.Capture{}, assistpatch.Refuse("hold has no delivered source")
	}
	base, err := e.patchBase(ctx, b, wanted)
	if err != nil {
		return assistpatch.Capture{}, err
	}
	c, err := submission.Capture(ctx, base.Files, s.Overlay)
	if err != nil {
		return assistpatch.Capture{}, err
	}
	// Enforce the overlay/ignore/conflict limits before applying or matching source.
	next, err := e.composeHeldPatch(ctx, r, s, heldCapture{capture: c})
	if err != nil {
		return assistpatch.Capture{}, err
	}
	if !submittedMatchesFold(c, next, base.Files) {
		return assistpatch.Capture{}, assistpatch.Refuse("patch includes ignored files")
	}
	return c, nil
}

func (e *Executor) applyHeldPatch(ctx context.Context, h model.LiveHold, c assistpatch.Capture) error {
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > assistpatch.MaxWire {
		return assistpatch.Refuse("patch exceeds byte bound")
	}
	id := "patch-apply-" + sourcecontract.Digest(raw)
	command, err := e.patchOperation(ctx, h, "apply", id)
	if err != nil {
		return err
	}
	out, diagnostic := &boundedOutput{limit: 4096}, &boundedOutput{limit: 4096}
	err = e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, In: bytes.NewReader(raw), Out: out, Err: diagnostic})
	if holdRefusal(err) {
		return err
	}
	f, _, ok := holdReply(diagnostic.body.Bytes())
	matched := ok && f.Generation == h.Generation && f.OperationID == id
	if matched && f.Type == "refused" {
		return appliedPatchRefusal(f)
	}
	if err != nil || !matched || f.Type != "exit" {
		return e.appliedPatchResult(ctx, h, id)
	}
	return nil
}

func appliedPatchRefusal(frame holdFrame) error {
	if refusal := model.HoldGitInspectionError(frame.Refusal); refusal != nil {
		return refusal
	}
	if frame.Reason == assistpatch.CaptureReason {
		return assistpatch.CaptureUnavailable()
	}
	return assistpatch.Refuse(frame.Reason)
}

func (e *Executor) appliedPatchResult(ctx context.Context, h model.LiveHold, id string) error {
	retry, cancel := context.WithTimeout(ctx, holdRecoveryGrace)
	defer cancel()
	for waitHoldRecovery(retry, 50*time.Millisecond) {
		err, complete := e.patchCall(ctx, h, holdPatchCall{op: "capture-result", id: id})
		if complete {
			return err
		}
	}
	return assistpatch.Unavailable()
}

func (e *Executor) submittedCaptureCycle(ctx context.Context, q HoldResumeRequest, r stateport.Run, s assistpatch.State) (model.AssistCycle, error) {
	cycle, err := e.patchCaptureCycle(ctx, q, r, s)
	if err != nil {
		return cycle, err
	}
	if cycle.Patch.State == "sealed" {
		if q.Patch == "" {
			return cycle, nil
		}
		return cycle, e.matchSubmittedCapture(ctx, q, r, sealedCapture{cycle: cycle, head: s})
	}
	return cycle, e.submitHeldPatch(ctx, q, r, s)
}

func (e *Executor) matchSubmittedCapture(ctx context.Context, q HoldResumeRequest, r stateport.Run, in sealedCapture) error {
	before, err := e.beforeSealedCapture(ctx, q, r, in.cycle)
	if err != nil {
		return err
	}
	submitted, err := e.captureSubmission(ctx, q, r, before)
	if err != nil {
		return err
	}
	captured, err := e.readSubmittedCapture(ctx, q.Hold, &in.capture)
	matched := false
	defer func() {
		if captured && !matched {
			_ = e.patchRPC(ctx, q.Hold, "unseal", nil)
		}
	}()
	if err != nil {
		return err
	}

	// The submission is only its own contribution. Independent edits must
	// still participate in the complete sealed chain/digest/size check below.
	for p, change := range submitted.Changes {
		captured, ok := in.capture.Changes[p]
		if !ok && change.Before == change.File.Stamp() {
			continue
		}
		if !ok || captured.Before != change.Before || captured.File.Stamp() != change.File.Stamp() {
			return assistpatch.Refuse("sealed source changed")
		}
	}
	err = e.matchSealedCapture(ctx, q, r, in)
	matched = err == nil
	return err
}

// A sealed submission retry normally previews. A running inspection must be
// stopped for resume, so capture and retain the same generation's freeze.
func (e *Executor) readSubmittedCapture(ctx context.Context, h model.LiveHold, capture *assistpatch.Capture) (bool, error) {
	err := e.patchRPC(ctx, h, "preview", capture)
	if err == nil || publicerr.Classify(err).ID != model.HoldGitInspectionActive {
		return false, err
	}
	return true, e.patchRPC(ctx, h, "capture", capture)
}

func submittedMatchesFold(c assistpatch.Capture, next assistpatch.State, base map[string]assistpatch.File) bool {
	for p, change := range c.Changes {
		f, ok := next.Overlay[p]
		if !ok {
			f, ok = base[p]
		}
		if !ok {
			f.Deleted = true
		}
		if f.Stamp() != change.File.Stamp() {
			return false
		}
	}
	return true
}
