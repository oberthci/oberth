package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (e *Executor) sealedPatchFormat(ctx context.Context, run string, cycle model.AssistCycle, head assistpatch.State) (assistpatch.PatchFormat, error) {
	if cycle.AfterDigest == head.Chain {
		return head.PatchFormat, nil
	}
	if format, ok := head.SealedFormats[cycle.AfterDigest]; ok {
		return format, nil
	}
	if e.config.PatchStore == nil {
		return 0, assistpatch.Unavailable()
	}
	return e.config.PatchStore.Format(ctx, run, cycle.AfterDigest)
}

// A committed save can lose its acknowledgment, causing the deferred unseal.
// Re-establish the helper's freeze only if folding the new capture from the
// durable preimage reproduces this exact sealed cycle, without advancing it.
func (e *Executor) ensureSealedCapture(ctx context.Context, q HoldResumeRequest, r stateport.Run, in sealedCapture) error {
	cycle := in.cycle
	if cycle.Cause == "source_unavailable" {
		return assistpatch.Unavailable()
	}
	var capture assistpatch.Capture
	if err, _ := e.patchCall(ctx, q.Hold, holdPatchCall{op: "capture-result", id: "patch-capture", value: &capture}); err == nil {
		return nil
	}
	matched := false
	defer func() {
		if !matched {
			_ = e.patchRPC(ctx, q.Hold, "unseal", nil)
		}
	}()
	if err := e.patchRPC(ctx, q.Hold, "capture", &capture); err != nil {
		return err
	}
	in.capture = capture
	if err := e.matchSealedCapture(ctx, q, r, in); err != nil {
		current, readErr := e.config.Runs.Run(ctx, r.ID)
		if readErr != nil {
			return readErr
		}
		// Keep the sealed patch and its chain available for evidence/export.
		// The cause blocks this cycle from dispatching any later capture.
		action := patchCycleQuery(q)
		action.Kind, action.Step, action.Revision = "cycle", q.Hold.Step, current.Revision
		action.Cycle.Operation, action.Cycle.Cause = "checkpoint", "source_unavailable"
		if saveErr := e.config.Runs.Assist(ctx, stateport.Action{Actor: cycle.Actor}, action); saveErr != nil {
			return saveErr
		}
		return err
	}
	matched = true
	return nil
}

type sealedCapture struct {
	cycle   model.AssistCycle
	capture assistpatch.Capture
	head    assistpatch.State
}

func (e *Executor) beforeSealedCapture(ctx context.Context, q HoldResumeRequest, r stateport.Run, cycle model.AssistCycle) (assistpatch.State, error) {
	before := assistpatch.Empty()
	if cycle.BeforeDigest != assistpatch.EmptyChain() {
		if e.config.PatchStore == nil {
			return before, assistpatch.Unavailable()
		}
		prior, err := e.config.PatchStore.Load(ctx, r.ID, cycle.BeforeDigest)
		if err != nil || !prior.Valid() || prior.Manifest.Run != r.ID || prior.Manifest.Commit != q.Binding.Revision.Commit || prior.Manifest.NativeUID != q.Binding.Workflow.UID || prior.Manifest.Chain != cycle.BeforeDigest {
			return before, assistpatch.Unavailable()
		}
		before.Overlay, before.Chain = prior.Files, cycle.BeforeDigest
	}
	return before, nil
}

func (e *Executor) matchSealedCapture(ctx context.Context, q HoldResumeRequest, r stateport.Run, in sealedCapture) error {
	format, err := e.sealedPatchFormat(ctx, r.ID, in.cycle, in.head)
	if err != nil {
		return err
	}
	before, err := e.beforeSealedCapture(ctx, q, r, in.cycle)
	if err != nil {
		return err
	}
	wanted := patchPaths(before.Overlay)
	for p := range in.capture.Changes {
		wanted[p] = true
	}
	b, _ := mainBinding(r)
	base, err := e.patchBase(ctx, b, wanted)
	if err != nil {
		return err
	}
	before.Base = base.Files
	before.IgnoredTracked, before.Tracked = base.IgnoredTracked, holdTrackedOutputs(r.Admission.Workflow, base.Tracked)
	next, err := before.FoldForFormat(in.cycle.Sequence, in.capture, base, format)
	if err != nil || next.Chain != in.cycle.AfterDigest || sourcecontract.Digest(next.Patch) != in.cycle.Patch.Digest || int64(len(next.Patch)) != in.cycle.Patch.Size {
		return assistpatch.Refuse("sealed source changed")
	}
	return nil
}
