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
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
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
	if o.delivered == nil && o.manifestErr == nil {
		// A failed delivery stays unavailable for this Pod. Authored commands
		// and inspections can write this path after the first hold entry.
		o.manifestErr = o.readManifest()
	}
	o.snapshot, o.captureErr = assistpatch.SnapshotRoot(ctx, o.sourceRoot())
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
	return o.runtime.env("OBERTH_HOLD_SOURCE") == "1" && !o.captured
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
	defer o.unlock()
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
	// Only the server's own delivery receipt can authorize Pod-local policy.
	// A missing/mismatched receipt permanently disables it for this owner.
	if r.ManifestDigest == "" || r.ManifestDigest != o.manifestDigest {
		o.manifestErr = assistpatch.CaptureUnavailable()
	}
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
	if o.manifestErr != nil {
		// Without delivery policy, only a byte-for-byte unchanged workspace can
		// resume safely. Never infer ignore rules or authorized patch preimages.
		if op != "capture" {
			return nil, o.manifestErr
		}
		o.stopLocked()
		now, err := assistpatch.SnapshotRoot(ctx, o.sourceRoot())
		if err != nil || !maps.Equal(o.snapshot, now) {
			return nil, assistpatch.CaptureUnavailable()
		}
		o.captured = true
		o.candidate = assistpatch.Capture{}
		return o.candidate, nil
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
