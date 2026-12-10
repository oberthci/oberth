package main

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type holdNative interface {
	PickupHold(context.Context, nativebinding.RunBinding, model.LiveHold) error
	RunPatch(context.Context, nativebinding.RunBinding, assistpatch.ReadRequest) (assistpatch.PageResult, error)
	HoldResume(context.Context, argojob.HoldResumeRequest) error
	Find(context.Context, stateport.Run) (nativebinding.RunBinding, bool, error)
	LiveHolds(context.Context, stateport.Run) ([]model.LiveHold, error)
	HoldExec(context.Context, argojob.HoldExecRequest) (argojob.ExecResult, error)
	Abandon(context.Context, nativebinding.RunBinding, model.LiveHold) error
}

type heldRuns struct{ native holdNative }

func recordedRunBinding(r stateport.Run) nativebinding.RunBinding {
	return nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()}, RepositoryID: r.RepositoryID, RunID: r.ID, Revision: r.Admission.SourceReceipt.Revision, Ref: r.Ref, Trigger: string(r.Origin.Trigger), Identity: r.Admission.Digest, SpecSHA256: r.Admission.SpecDigest}
}

func (h heldRuns) binding(ctx context.Context, r stateport.Run) (nativebinding.RunBinding, error) {
	b, found, err := h.native.Find(ctx, r)
	if err == nil && !found {
		err = publicerr.New(publicerr.Conflict, "The run has no native workflow.", "List the run's active holds before acting.", nil)
	}
	return b, err
}
func (h heldRuns) List(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
	return h.native.LiveHolds(ctx, r)
}
func (h heldRuns) Abandon(ctx context.Context, r stateport.Run, hold model.LiveHold) error {
	b, err := h.binding(ctx, r)
	if err != nil {
		return err
	}
	return h.native.Abandon(ctx, b, hold)
}
func (h heldRuns) Exec(ctx context.Context, r stateport.Run, hold model.LiveHold, q service.HoldInspection) (apicontract.ExecResult, error) {
	b, err := h.binding(ctx, r)
	if err != nil {
		return apicontract.ExecResult{}, err
	}
	out, err := h.native.HoldExec(ctx, argojob.HoldExecRequest{Binding: b, Hold: hold, Command: q.Args.Argv, Timeout: time.Duration(q.Args.TimeoutS) * time.Second, BeforeExec: q.BeforeExec})
	return apicontract.ExecResult{Stdout: out.Stdout, Stderr: out.Stderr, Remedy: out.Remedy, ExitCode: out.ExitCode, Truncated: out.Truncated}, err
}

func (h heldRuns) Resume(ctx context.Context, r stateport.Run, hold model.LiveHold, q service.HoldResumption) error {
	b, err := h.binding(ctx, r)
	if err != nil {
		return err
	}
	return h.native.HoldResume(ctx, argojob.HoldResumeRequest{Binding: b, Hold: hold, BeforeResume: q.BeforeResume, BeforeDispatch: q.BeforeDispatch})
}

func (h heldRuns) Pickup(ctx context.Context, r stateport.Run, hold model.LiveHold) error {
	b, err := h.binding(ctx, r)
	if err != nil {
		return err
	}
	return h.native.PickupHold(ctx, b, hold)
}
