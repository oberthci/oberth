package argojob

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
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
	if !patchOnlyStep(r, q.Hold.Step) {
		return assistpatch.Refuse("patch requires a patch-only hold")
	}
	submission, err := assistpatch.ParseSubmission(ctx, q.Patch)
	if err != nil {
		return err
	}
	wanted := patchPaths(s.Overlay)
	for _, p := range submission.Paths {
		wanted[p] = true
	}
	b, ok := mainBinding(r)
	if !ok {
		return assistpatch.Refuse("hold has no delivered source")
	}
	base, err := e.patchBase(ctx, b, wanted)
	if err != nil {
		return err
	}
	c, err := submission.Capture(ctx, base.Files, s.Overlay)
	if err != nil {
		return err
	}
	// Enforce the existing overlay/ignore/conflict limits before touching the Pod.
	next, err := e.composeHeldPatch(ctx, r, s, heldCapture{capture: c})
	if err != nil {
		return err
	}
	if !submittedMatchesFold(c, next, base.Files) {
		return assistpatch.Refuse("patch includes ignored files")
	}
	return e.applyHeldPatch(ctx, q.Hold, c)
}

func (e *Executor) applyHeldPatch(ctx context.Context, h model.LiveHold, c assistpatch.Capture) error {
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > assistpatch.MaxWire {
		return assistpatch.Refuse("patch exceeds byte bound")
	}
	id := "patch-apply-" + sourcecontract.Digest(raw)
	out, diagnostic := &boundedOutput{limit: 4096}, &boundedOutput{limit: 4096}
	err = e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, "apply", id), In: bytes.NewReader(raw), Out: out, Err: diagnostic})
	if holdRefusal(err) {
		return err
	}
	f, _, ok := holdReply(diagnostic.body.Bytes())
	matched := ok && f.Generation == h.Generation && f.OperationID == id
	if matched && f.Type == "refused" {
		return assistpatch.Refuse(f.Reason)
	}
	if err != nil || !matched || f.Type != "exit" {
		return e.appliedPatchResult(ctx, h, id)
	}
	return nil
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
	if err != nil || cycle.Patch.State == "sealed" {
		return cycle, err
	}
	return cycle, e.submitHeldPatch(ctx, q, r, s)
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
