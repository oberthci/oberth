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
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	values, err := e.patchSecrets(ctx, r)
	defer func() {
		for _, v := range values {
			clear(v)
		}
	}()
	if err != nil {
		return assistpatch.Refuse("patch secret check unavailable")
	}
	if _, err = assistpatch.Page(next, assistpatch.ReadRequest{Limit: 1}, values); err != nil {
		return err
	}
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
	return e.newestPatchPod(ctx, b, r)
}

func (e *Executor) dropPatch(id string) error {
	e.patches.Drop(id)
	if e.config.PatchStore != nil {
		return e.config.PatchStore.Drop(id)
	}
	return nil
}
