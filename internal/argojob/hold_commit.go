package argojob

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/stateport"
)

func (e *Executor) resumeHeldCommit(ctx context.Context, q HoldResumeRequest, w *wf.Workflow, id string) error {
	cycle, err := e.config.Runs.AssistCycle(ctx, patchCycleQuery(q))
	if err != nil {
		return err
	}
	return e.patches.With(ctx, q.Binding.RunID, func(slot *assistpatch.State, _ bool) error {
		if cycle.FixSHA != "" {
			return e.resendHeldCommit(ctx, q, cycle, slot)
		}
		next, err := e.prepareHeldCommit(ctx, &q, w, cycle)
		if err != nil {
			return err
		}
		if err = e.retainAssist(ctx, q, w); err != nil {
			return err
		}
		if err = e.dispatchHeld(ctx, q, id); err != nil {
			return err
		}
		*slot = next
		return nil
	})
}

// The helper still holds this generation, so the recorded dispatch never reached
// it. A repeated request stages the sealed fix again under the same operation ID,
// which the helper runs at most once even if the first dispatch arrives late.
func (e *Executor) resendHeldCommit(ctx context.Context, q HoldResumeRequest, cycle model.AssistCycle, slot *assistpatch.State) error {
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	base, ok := mainBinding(r)
	fix, matched := heldCommitBinding(q.CommitSource, base)
	if !ok || !matched || fix.Revision.Commit != cycle.FixSHA || r.Assistance.Patch.Version != cycle.Sequence {
		return assistpatch.Unavailable()
	}
	if err = e.restorePatch(ctx, q.Binding, r, slot); err != nil {
		return err
	}
	stage := heldCommitStage{id: fmt.Sprintf("cycle-%d", cycle.Sequence), fix: fix, patch: *slot}
	if err = e.stageHeldCommit(ctx, q, stage); err != nil {
		return err
	}
	patch := cycle.Patch
	patch.Version = 0
	q.commitPatch = &stateport.AssistCycleChange{FixSHA: cycle.FixSHA, Patch: &patch, BeforeDigest: cycle.BeforeDigest, AfterDigest: cycle.AfterDigest}
	return e.dispatchHeld(ctx, q, stage.id)
}

func (e *Executor) prepareHeldCommit(ctx context.Context, q *HoldResumeRequest, w *wf.Workflow, cycle model.AssistCycle) (assistpatch.State, error) {
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return assistpatch.State{}, err
	}
	in, err := e.commitPatchInputs(ctx, *q, w, r)
	if err != nil {
		return assistpatch.State{}, err
	}
	fix, before := in.fix, in.before
	next, err := e.buildCommitPatch(ctx, r, cycle.Sequence, in)
	if err != nil {
		return assistpatch.State{}, err
	}
	next.ExportParts = map[string]assistpatch.ExportPart{q.Hold.Step: {Files: next.Overlay}}
	e.checkCombinedExport(ctx, r, q.Hold.Step, &next)
	part := next.ExportParts[q.Hold.Step]
	part.CheckedDigest = next.CheckedDigest
	next.ExportParts[q.Hold.Step] = part
	if err = e.stageHeldCommit(ctx, *q, heldCommitStage{id: fmt.Sprintf("cycle-%d", cycle.Sequence), fix: fix, patch: next}); err != nil {
		return assistpatch.State{}, err
	}
	if err = e.checkpointPatch(ctx, *q, before, next); err != nil {
		return assistpatch.State{}, err
	}
	persisted, err := e.config.PatchStore.Load(ctx, r.ID, next.Chain)
	if err != nil {
		return assistpatch.State{}, err
	}
	next.ExportParts, next.CheckedDigest = persisted.ExportParts, persisted.CheckedDigest
	w, err = e.patchCaptureWorkflow(ctx, q.Binding, w)
	if err != nil {
		return assistpatch.State{}, err
	}
	flight := patchFlight{run: r, workflow: w, heldStep: q.Hold.Step, captured: e.config.Now(), changed: before.Metadata.Digest != next.Metadata.Digest, deliveries: e.patchDeliveries(ctx, r.ID)}
	passed, flying, err := patchSourceInvalidation(ctx, flight)
	if err != nil {
		return assistpatch.State{}, err
	}
	patch := next.Metadata
	patch.Version = 0
	q.commitPatch = &stateport.AssistCycleChange{FixSHA: fix.Revision.Commit, Patch: &patch, BeforeDigest: before.Chain, AfterDigest: next.Chain, PassedBeforePatch: passed, PrePatchInFlight: flying}
	notifyPatchExport(*q, next, r)
	return next, nil
}

// commitPatchInput pairs the admitted source with the pushed fix and the patch
// that the run recorded before it.
type commitPatchInput struct {
	base, fix sourcecontract.Binding
	before    assistpatch.State
}

// heldCommitStage is one fix checkout for one rerun operation.
type heldCommitStage struct {
	id    string
	fix   sourcecontract.Binding
	patch assistpatch.State
}

func (e *Executor) commitPatchInputs(ctx context.Context, q HoldResumeRequest, w *wf.Workflow, r stateport.Run) (commitPatchInput, error) {
	base, ok := mainBinding(r)
	fix, matched := heldCommitBinding(q.CommitSource, base)
	if !ok || !matched || !heldHasMain(r, w, q.Hold) {
		return commitPatchInput{}, assistpatch.Refuse("hold has no delivered source")
	}
	if e.config.PatchStore == nil || e.config.AssistChanges == nil {
		return commitPatchInput{}, assistpatch.Unavailable()
	}
	before, err := e.commitPatchPredecessor(ctx, r.ID)
	return commitPatchInput{base: base, fix: fix, before: before}, err
}

func heldCommitBinding(bindings []sourcecontract.Binding, base sourcecontract.Binding) (sourcecontract.Binding, bool) {
	for _, fix := range bindings {
		if fix.Descriptor.Kind == sourcecontract.Main && fix.Revision.Repository == base.Revision.Repository && fix.RepositoryID == base.RepositoryID && fix.Path == base.Path {
			return fix, true
		}
	}
	return sourcecontract.Binding{}, false
}

func (e *Executor) commitPatchPredecessor(ctx context.Context, run string) (assistpatch.State, error) {
	prior, err := e.config.Runs.AssistPatchHead(ctx, run)
	before := assistpatch.Empty()
	if err != nil {
		return before, err
	}
	if prior.Patch.State == "blocked" {
		return before, assistpatch.Unavailable()
	}
	if prior.AfterDigest != "" {
		before.Chain, before.Metadata = prior.AfterDigest, prior.Patch
	}
	return before, nil
}

func (e *Executor) buildCommitPatch(ctx context.Context, r stateport.Run, seq int64, in commitPatchInput) (assistpatch.State, error) {
	paths, err := e.config.AssistChanges(ctx, in.base.Revision, in.fix.Revision.Commit, assistpatch.MaxFiles)
	if err != nil {
		return assistpatch.State{}, assistpatch.Unavailable(err)
	}
	old, err := e.patchBase(ctx, in.base, paths)
	if err != nil {
		return assistpatch.State{}, err
	}
	changed, err := e.patchBase(ctx, in.fix, paths)
	if err != nil {
		return assistpatch.State{}, err
	}
	old.Tracked = holdTrackedOutputs(r.Admission.Workflow, old.Tracked)
	return in.before.Replace(seq, old, assistpatch.CommitFiles{Commit: in.fix.Revision.Commit, Files: changed.Files, Paths: paths})
}

func (e *Executor) stageHeldCommit(ctx context.Context, q HoldResumeRequest, stage heldCommitStage) error {
	body, _, err := e.config.AssistSource(ctx, stage.fix)
	if err != nil {
		return assistpatch.Unavailable(err)
	}
	defer body.Close()
	manifest, err := stage.patch.Manifest(q.Binding.RunID, q.Binding.Revision.Commit, q.Binding.Workflow.UID, q.Hold.PodUID).Encode()
	if err != nil {
		return err
	}
	payload, err := commitArchivePayload(ctx, body, manifest)
	if err != nil {
		return err
	}
	if err = e.verifyHold(ctx, q.Binding, q.Hold); err != nil {
		return holdActionError(err)
	}
	command := append(holdOperation(q.Hold, "stage-commit", stage.id), "--fix-sha", stage.fix.Revision.Commit)
	output := &boundedOutput{limit: 64 << 10}
	err = e.execHold(ctx, ExecRequest{Pod: q.Hold.PodName, Container: "main", Command: command, In: payload, Out: io.Discard, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if err != nil || !ok || frame.Type != "exit" || frame.Code != 0 || frame.Generation != q.Hold.Generation || frame.OperationID != stage.id {
		if refusal := holdInputRefusal(frame, q.Hold, stage.id); refusal != nil {
			return refusal
		}
		return assistpatch.Unavailable(err)
	}
	return nil
}

type commitArchiveHeader struct {
	Bytes    int64
	Digest   string
	Manifest []byte
}

func commitArchivePayload(ctx context.Context, body io.Reader, manifest []byte) (io.Reader, error) {
	archive, ok := body.(io.ReadSeeker)
	if !ok {
		return nil, assistpatch.Unavailable()
	}
	hash := sha256.New()
	bounded := io.LimitReader(body, sourcedelivery.MaxMainArchiveBytes+1)
	size, err := io.Copy(hash, &commitArchiveReader{ctx: ctx, Reader: bounded})
	if err != nil || size == 0 || size > sourcedelivery.MaxMainArchiveBytes {
		return nil, assistpatch.Unavailable(err)
	}
	if _, err = archive.Seek(0, io.SeekStart); err != nil {
		return nil, assistpatch.Unavailable(err)
	}
	var header bytes.Buffer
	if err = writeHoldFrame(&header, commitArchiveHeader{Bytes: size, Digest: fmt.Sprintf("%x", hash.Sum(nil)), Manifest: manifest}); err != nil {
		return nil, err
	}
	return io.MultiReader(&header, io.LimitReader(body, size)), nil
}

type commitArchiveReader struct {
	ctx context.Context
	io.Reader
}

func (r *commitArchiveReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
