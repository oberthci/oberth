package argojob

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (o *holdOwner) sourceRoot() string {
	if o.runtime.sourceRoot != "" {
		return o.runtime.sourceRoot
	}
	return "/work/src"
}
func (o *holdOwner) captureEntry(ctx context.Context) {
	o.captureInputs(ctx)
	if o.runtime.env("OBERTH_HOLD_SOURCE") != "1" {
		return
	}
	ctx, cancel := context.WithDeadline(ctx, o.runtime.now().Add(min(o.remainingLocked(), 30*time.Second)))
	defer cancel()
	if o.delivered == nil {
		if err := o.readManifest(); err != nil {
			o.captureErr = err
			return
		}
	}
	o.snapshot, o.captureErr = assistpatch.SnapshotRoot(ctx, o.sourceRoot())
}
func (o *holdOwner) readManifest() error {
	b, err := os.ReadFile(filepath.Join(o.runtime.root, assistpatch.ManifestFile))
	if err != nil {
		return assistpatch.Unavailable()
	}
	m, err := assistpatch.DecodeManifest(b)
	if err != nil || m.PodUID != o.config.uid {
		return assistpatch.Unavailable()
	}
	o.manifest = m
	o.delivered = maps.Clone(m.Files)
	return nil
}
func (o *holdOwner) acceptCapture() {
	if !o.captured {
		return
	}
	for p, c := range o.candidate.Changes {
		o.delivered[p] = c.File.Stamp()
	}
	o.candidate = assistpatch.Capture{}
	o.captured = false
}
func (o *holdOwner) unseal() {
	o.captured = false
	o.candidate = assistpatch.Capture{}
	if o.closing && !o.closed {
		o.closing = false
		o.stopped = make(chan struct{})
	}
}
func (o *holdOwner) patchRequest(ctx context.Context, r holdRequest, stream *holdStream) {
	o.mu.Lock()
	defer o.mu.Unlock()
	frame := o.replyLocked(r)
	if frame.Type != "" && frame.Type != "held" {
		_ = stream.send(frame)
		return
	}
	if r.Op == "unseal" {
		o.unseal()
		_ = stream.send(holdFrame{Type: "exit", Generation: o.generation, OperationID: r.OperationID})
		return
	}
	ctx, cancel := context.WithDeadline(ctx, o.runtime.now().Add(min(o.remainingLocked(), 30*time.Second)))
	defer cancel()
	value, err := o.patchValue(ctx, r.Op)
	if err != nil {
		if r.Op == "capture" {
			o.unseal()
		}
		_ = stream.send(holdFrame{Type: "refused", Reason: publicerr.Classify(err).Reason()})
		return
	}
	sendPatchValue(stream, value, holdFrame{Type: "exit", Generation: o.generation, OperationID: r.OperationID})
}
func (o *holdOwner) patchValue(ctx context.Context, op string) (any, error) {
	if o.snapshot == nil || o.captureErr != nil {
		return nil, assistpatch.Unavailable()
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
	o.stopLocked()
	o.captured = true
	var err error
	o.candidate, err = assistpatch.CollectSource(ctx, o.sourceRoot(), o.snapshot, assistpatch.SourcePolicy{Ignores: o.manifest.Ignores, IgnoredTracked: o.manifest.IgnoredTracked, Tracked: o.manifest.Tracked, Excludes: excludes})
	o.candidate.Delivered = o.delivered
	return o.candidate, err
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
