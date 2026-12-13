package main

import (
	"context"
	"errors"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (h heldRuns) Patch(ctx context.Context, r stateport.Run, q apicontract.RunPatchArgs) (apicontract.RunPatch, error) {
	b := recordedRunBinding(r)
	if b.Validate() != nil {
		return apicontract.RunPatch{}, assistpatch.Unavailable()
	}
	p, err := h.native.RunPatch(ctx, b, assistpatch.ReadRequest{Step: q.Step, Digest: q.SHA256, Offset: q.ByteOffset, Limit: q.MaxBytes})
	if err != nil {
		var absent *gitport.AbsentError
		if terminalRun(r.Status) && errors.As(err, &absent) {
			failure := publicerr.New(publicerr.InvalidTransition, stateport.AssistPatchSourceGone, "Push your reviewed patch for a fresh run.", absent)
			failure.ID = "assist_patch"
			return apicontract.RunPatch{}, failure
		}
		return apicontract.RunPatch{}, err
	}
	return apicontract.RunPatch{BaseCommit: b.Revision.Commit, SHA256: p.Metadata.Digest, Version: p.Metadata.Version, Files: p.Metadata.Files, Bytes: p.Metadata.Size, Complete: p.Next == nil, Available: true, Patch: p.Patch, NextByteOffset: p.Next}, nil
}
