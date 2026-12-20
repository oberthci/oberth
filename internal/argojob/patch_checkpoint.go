package argojob

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
)

func (e *Executor) checkpointPatch(ctx context.Context, q HoldResumeRequest, before, next assistpatch.State) error {
	if e.config.PatchStore == nil {
		return nil
	}
	// Persist the server check alongside the exact sealed bytes. Helper recovery
	// cannot supply this evidence or authorize export after credentials expire.
	m := next.Manifest(q.Binding.RunID, q.Binding.Revision.Commit, q.Binding.Workflow.UID, q.Hold.PodUID)
	return e.config.PatchStore.SaveRetaining(ctx, before.Chain, assistpatch.Recovery{Manifest: m, Files: next.Overlay, CheckedDigest: next.CheckedDigest, ExportParts: next.ExportParts}, e.endedPatch)
}

func (e *Executor) patchRecovery(ctx context.Context, b nativebinding.RunBinding, r stateport.Run) (assistpatch.Recovery, error) {
	head, err := e.config.Runs.AssistPatchHead(ctx, r.ID)
	if err != nil {
		return assistpatch.Recovery{}, err
	}
	if e.config.PatchStore != nil {
		rec, err := e.config.PatchStore.Load(ctx, r.ID, head.AfterDigest)
		if err == nil {
			m := rec.Manifest
			encoded, err := m.Encode()
			if err != nil {
				return assistpatch.Recovery{}, err
			}
			if _, err = assistpatch.DecodeManifest(encoded); err != nil || !recordedManifest(m, b, r) || m.PodUID != head.PodUID {
				return assistpatch.Recovery{}, assistpatch.Unavailable()
			}
			return rec, nil
		}
	}
	if head.FixSHA != "" {
		return assistpatch.Recovery{}, assistpatch.Unavailable()
	}
	// Older checkpoints may have metadata only. Keep verified held-Pod recovery
	// for those runs; never substitute an unpatched source stream.
	rec, err := e.checkpointPatchPod(ctx, b, r)
	rec.ExportParts = nil
	rec.CheckedDigest = "" // A Pod cannot attest its own patch is safe to export.
	return rec, err
}

func recordedManifest(m assistpatch.Manifest, b nativebinding.RunBinding, r stateport.Run) bool {
	patch := r.Assistance.Patch
	return m.Run == r.ID && m.Commit == b.Revision.Commit && m.NativeUID == b.Workflow.UID && m.Version == patch.Version && m.Patch == patch.Digest
}

// Collection releases memory; the checkpoint sweep owns durable retention.
func (e *Executor) dropPatch(_ context.Context, t *tracking) {
	if t.patchCleanupDone {
		return
	}
	t.patchCleanupDone = true
	id := t.binding.RunID
	e.patches.Drop(id)
}

// Terminal metadata may precede the final capture/save. Keep the operation
// gate until eviction is synced, without waiting under the storage mutex.
func (e *Executor) endedPatch(ctx context.Context, id string) (time.Time, func(), error) {
	release, ok := e.patches.TryLock(id)
	if !ok {
		return time.Time{}, nil, nil
	}
	r, err := e.config.Runs.Run(ctx, id)
	if err != nil {
		release()
		return time.Time{}, nil, err
	}
	if terminalChild(r) && r.FinishedAt != nil {
		return *r.FinishedAt, release, nil
	}
	release()
	return time.Time{}, nil, nil
}
