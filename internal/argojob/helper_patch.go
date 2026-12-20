package argojob

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func (o *holdOwner) sourceRoot() string { return o.runtime.sourceDirectory() }
func (r holdRuntime) sourceDirectory() string {
	if r.sourceRoot != "" {
		return r.sourceRoot
	}
	return "/work/src"
}
func (o *holdOwner) captureEntry(ctx context.Context) {
	o.captureInputs(ctx)
	if o.patchOnly() {
		o.delivered = map[string]assistpatch.Stamp{}
		return
	}
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return
	}
	ctx, cancel := context.WithDeadline(ctx, o.runtime.now().Add(min(o.remainingLocked(), 30*time.Second)))
	defer cancel()
	if o.delivered == nil && o.manifestErr == nil {
		// A failed delivery stays unavailable for this Pod. Authored commands
		// and inspections can write this path after the first hold entry.
		o.manifestErr = o.readManifest()
	}
	o.gitIndex = nil
	o.snapshot, o.captureErr = assistpatch.SnapshotRoot(ctx, o.sourceRoot())
	if o.captureErr == nil {
		o.gitIndex, o.captureErr = assistpatch.SaveGitIndex(ctx, o.sourceRoot())
	}
}
func (o *holdOwner) readManifest() error {
	f, err := os.OpenFile(filepath.Join(o.runtime.root, assistpatch.ManifestFile), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return assistpatch.CaptureUnavailable()
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > assistpatch.MaxManifest {
		return assistpatch.CaptureUnavailable()
	}
	b, err := io.ReadAll(io.LimitReader(f, assistpatch.MaxManifest+1))
	if err != nil {
		return assistpatch.CaptureUnavailable()
	}
	m, err := assistpatch.DecodeManifest(b)
	if err != nil || m.PodUID != o.config.uid {
		return assistpatch.CaptureUnavailable()
	}
	o.manifest = m
	o.manifestDigest = sourcecontract.Digest(b)
	o.delivered = make(map[string]assistpatch.Stamp, len(m.Files))
	maps.Copy(o.delivered, m.Files)
	return nil
}
func (o *holdOwner) sourceUnsealed() bool {
	if o.patchOnly() && len(o.candidate.Changes) == 0 {
		return false
	}
	return o.runtime.env("OBERTH_HOLD_SOURCE") == "1" && !o.captured
}

func (o *holdOwner) acceptCapture() {
	if !o.captured {
		return
	}
	for p, c := range o.candidate.Changes {
		o.delivered[p] = c.File.Stamp()
	}
	o.resetCapture()
}

func (o *holdOwner) resetCapture() {
	o.candidate = assistpatch.Capture{}
	o.submissionComplete = false
	o.captured = false
	o.captureReply = nil
	o.undo = nil
}

func (o *holdOwner) unsealRequest(ctx context.Context, r holdRequest) holdFrame {
	o.unseal()
	frame := holdFrame{Type: "exit", Generation: o.generation, OperationID: r.OperationID}
	if r.Op != "revert" {
		return frame
	}
	if err := o.revertSubmission(ctx); err != nil {
		frame.Type, frame.Reason = "refused", publicerr.Classify(err).Reason()
	}
	return frame
}

// revertSubmission undoes the pending submission's writes after the server
// refused the resume before durably sealing it. Unseal alone keeps them.
func (o *holdOwner) revertSubmission(ctx context.Context) error {
	if o.patchOnly() || o.undo == nil {
		return nil
	}
	ctx, cancel := context.WithDeadline(ctx, o.runtime.now().Add(min(o.remainingLocked(), 30*time.Second)))
	defer cancel()
	undo := *o.undo
	o.undo = nil
	return assistpatch.RevertSubmitted(ctx, o.runtime.submittedRoot, undo)
}
func (o *holdOwner) unseal() {
	o.captured = false
	if !o.patchOnly() {
		o.candidate = assistpatch.Capture{}
	}
	o.captureReply = nil
	if o.closing && !o.closed {
		o.closing = false
		o.stopped = make(chan struct{})
	}
}

// Only these read the tree beside a running inspection. Capture and apply stop
// it first; a refused resume must still undo its patch and free the hold.
func patchWaitsForInspection(op string) bool {
	return op == "preview" || op == "rehydrate"
}

func (o *holdOwner) patchRequest(ctx context.Context, r holdRequest, stream *holdStream) {
	o.mu.Lock()
	defer o.unlock()
	frame := o.replyLocked(r)
	if frame.Type != "" && frame.Type != "held" {
		_ = stream.send(frame)
		return
	}
	if o.gitInspectionActive() && patchWaitsForInspection(r.Op) {
		_ = stream.send(inspectionGitRefusal(r, model.HoldGitInspectionActive))
		return
	}
	if r.Op == "unseal" || r.Op == "revert" {
		_ = stream.send(o.unsealRequest(ctx, r))
		return
	}
	o.checkReceipt(r)
	if r.Op == "apply" {
		o.submitRequest(ctx, r, stream)
		return
	}
	ctx, cancel := context.WithDeadline(ctx, o.runtime.now().Add(min(o.remainingLocked(), 30*time.Second)))
	defer cancel()
	if r.Op == "capture-result" {
		o.sendCaptureReply(r, stream)
		return
	}
	value, err := o.patchValue(ctx, r.Op)
	if r.Op == "capture" {
		if err != nil {
			o.unseal()
		}
		// Cleanup also kills the requesting exec. Keep its exact result for a
		// subsequent read, including refusals, without repeating the capture.
		o.captureReply = &holdCaptureReply{generation: r.Generation, id: r.OperationID, digest: r.ManifestDigest, value: value, err: err}
	}
	if err != nil {
		e := publicerr.Classify(err)
		_ = stream.send(holdFrame{Type: "refused", Generation: r.Generation, OperationID: r.OperationID, Refusal: e.ID, Reason: e.Reason(), Detail: e.Detail, Remedy: e.Remedy()})
		return
	}
	sendPatchValue(stream, value, holdFrame{Type: "exit", Generation: o.generation, OperationID: r.OperationID})
}

// Only the server's own delivery receipt can authorize Pod-local policy. A
// missing/mismatched receipt permanently disables it for this owner, so every
// request but unseal and revert carries it, apply and its result read included.
func (o *holdOwner) checkReceipt(r holdRequest) {
	if !o.patchOnly() && (r.ManifestDigest == "" || r.ManifestDigest != o.manifestDigest) {
		o.manifestErr = assistpatch.CaptureUnavailable()
	}
}
func (o *holdOwner) patchValue(ctx context.Context, op string) (any, error) {
	if o.patchOnly() {
		return o.submittedValue(op)
	}
	if op == "capture" {
		if err := o.stopForCapture(ctx); err != nil {
			return nil, err
		}
	}
	if o.gitRestoreFailed {
		return nil, model.HoldGitInspectionError(model.HoldGitRestorationFailed)
	}
	if o.snapshot == nil || o.captureErr != nil {
		return nil, assistpatch.Unavailable()
	}
	if o.manifestErr != nil {
		return o.unchangedCapture(ctx, op)
	}
	if op == "rehydrate" {
		files, err := assistpatch.Rehydrate(ctx, o.sourceRoot(), o.snapshot, o.manifest)
		return assistpatch.Recovery{Manifest: o.manifest, Files: files}, err
	}
	var excludes []string
	v := o.runtime.env("OBERTH_HOLD_EXCLUDES")
	if v != "" && json.Unmarshal([]byte(v), &excludes) != nil {
		return nil, assistpatch.Refuse("patch outputs unresolved")
	}
	if op == "preview" {
		candidate, err := assistpatch.CollectSource(ctx, o.sourceRoot(), o.snapshot, assistpatch.SourcePolicy{Ignores: o.manifest.Ignores, IgnoredTracked: o.manifest.IgnoredTracked, Tracked: o.manifest.Tracked, Excludes: excludes})
		candidate.Delivered = o.delivered
		return candidate, err
	}
	o.captured = true
	var err error
	o.candidate, err = assistpatch.CollectSource(ctx, o.sourceRoot(), o.snapshot, assistpatch.SourcePolicy{Ignores: o.manifest.Ignores, IgnoredTracked: o.manifest.IgnoredTracked, Tracked: o.manifest.Tracked, Excludes: excludes})
	o.candidate.Delivered = o.delivered
	return o.candidate, err
}

func (o *holdOwner) stopForCapture(ctx context.Context) error {
	o.stopLocked()
	if err := o.quiesceAndRestore(ctx); err != nil {
		return err
	}
	return o.gitIndex.Restore(ctx, o.sourceRoot())
}

func (o *holdOwner) unchangedCapture(ctx context.Context, op string) (any, error) {
	// Without delivery policy, only a byte-for-byte unchanged workspace can
	// resume safely. Never infer ignore rules or authorized patch preimages.
	if op != "capture" {
		return nil, o.manifestErr
	}
	now, err := assistpatch.SnapshotRoot(ctx, o.sourceRoot())
	if err == nil && o.snapshot[".git"] != now[".git"] {
		return nil, assistpatch.Refuse(assistpatch.GitMetadataReason)
	}
	if err != nil || !maps.Equal(o.snapshot, now) {
		return nil, assistpatch.CaptureUnavailable()
	}
	o.captured = true
	o.candidate = assistpatch.Capture{}
	return o.candidate, nil
}

type holdCaptureReply struct {
	generation int64
	id         string
	digest     string
	value      any
	err        error
}

func (o *holdOwner) sendCaptureReply(r holdRequest, stream *holdStream) {
	reply := o.captureReply
	frame := holdFrame{Type: "exit", Generation: r.Generation, OperationID: r.OperationID}
	if reply == nil || reply.generation != r.Generation || reply.id != r.OperationID || reply.digest != r.ManifestDigest {
		frame.Type, frame.Reason = "refused", "capture result unavailable"
		_ = stream.send(frame)
		return
	}
	if reply.err != nil {
		e := publicerr.Classify(reply.err)
		frame.Type, frame.Refusal, frame.Reason, frame.Detail, frame.Remedy = "refused", e.ID, e.Reason(), e.Detail, e.Remedy()
		_ = stream.send(frame)
		return
	}
	sendPatchValue(stream, reply.value, frame)
}
func sendPatchValue(stream *holdStream, value any, final holdFrame) {
	b, err := json.Marshal(value)
	if err != nil || len(b) > assistpatch.MaxWire {
		_ = stream.send(holdFrame{Type: "refused", Reason: "patch exceeds byte bound"})
		return
	}
	for len(b) > 0 {
		n := min(len(b), 64<<10)
		if stream.send(holdFrame{Type: "out", Data: b[:n]}) != nil {
			return
		}
		b = b[n:]
	}
	_ = stream.send(final)
}
