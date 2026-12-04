package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
)

func (e *Executor) checkpointPatch(ctx context.Context, q HoldResumeRequest, before, next assistpatch.State) error {
	if e.config.PatchStore == nil {
		return nil
	}
	// This is private resume state, like the held Pod's recovery manifest.
	// Export still resolves and checks current run secrets before disclosing bytes;
	// persistence must not require the write-only server role to read secrets.
	m := next.Manifest(q.Binding.RunID, q.Binding.Revision.Commit, q.Binding.Workflow.UID, q.Hold.PodUID)
	return e.config.PatchStore.Save(ctx, before.Chain, assistpatch.Recovery{Manifest: m, Files: next.Overlay})
}

func (e *Executor) patchRecovery(ctx context.Context, b nativebinding.RunBinding, r stateport.Run) (assistpatch.Recovery, error) {
	if e.config.PatchStore != nil {
		head, err := e.config.Runs.AssistPatchHead(ctx, r.ID)
		if err != nil {
			return assistpatch.Recovery{}, err
		}
		rec, err := e.config.PatchStore.Load(ctx, r.ID, head.AfterDigest)
		if err == nil {
			m := rec.Manifest
			encoded, err := m.Encode()
			if err != nil {
				return assistpatch.Recovery{}, err
			}
			if _, err = assistpatch.DecodeManifest(encoded); err != nil || m.Run != r.ID || m.Commit != b.Revision.Commit || m.NativeUID != b.Workflow.UID || m.PodUID != head.PodUID || m.Version != r.Assistance.Patch.Version || m.Patch != r.Assistance.Patch.Digest {
				return assistpatch.Recovery{}, assistpatch.Unavailable()
			}
			return rec, nil
		}
	}
	// Older checkpoints may have metadata only. Keep verified held-Pod recovery
	// for those runs; never substitute an unpatched source stream.
	return e.checkpointPatchPod(ctx, b, r)
}

const checkpointCleanupAttempts = 3

// Cleanup cannot indefinitely hold a terminal run or its native finalizer.
// Periodic sweeping remains responsible for bytes left after release.
func (e *Executor) dropPatch(ctx context.Context, t *tracking) error {
	if t.patchCleanupDone {
		return nil
	}
	id := t.binding.RunID
	e.patches.Drop(id)
	if e.config.PatchStore == nil {
		t.patchCleanupDone = true
		return nil
	}
	err := e.config.PatchStore.Drop(id)
	if err == nil {
		t.patchCleanupDone = true
		return nil
	}
	t.patchCleanupFailures++
	retry := armedPlan(t.plan)
	if !retry && e.config.Runs != nil {
		// A carried overlay can belong to a successor without an armed step.
		// Missing metadata must not turn checkpoint cleanup into a new fence.
		lookup, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
		r, readErr := e.config.Runs.Run(lookup, id)
		cancel()
		retry = readErr == nil && (r.Assistance.Count > 0 || r.Assistance.Patch.Version > 0)
	}
	if retry && t.patchCleanupFailures < checkpointCleanupAttempts {
		return err
	}
	t.patchCleanupDone = true
	e.config.Logger.WarnContext(ctx, "assist checkpoint cleanup abandoned; releasing run", "run_id", id, "attempts", t.patchCleanupFailures, "cause", err)
	return nil
}
