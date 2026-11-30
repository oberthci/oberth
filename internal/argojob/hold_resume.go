package argojob

import (
	"context"
	"errors"
	"strconv"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// HoldResumeRequest accepts the cycle before the one explicit native dispatch.
type HoldResumeRequest struct {
	Binding      nativebinding.RunBinding
	Hold         model.LiveHold
	BeforeResume func(context.Context) (string, error)
}

func holdOperation(h model.LiveHold, op, id string) []string {
	return []string{holdBinary, op, "--pod-uid", h.PodUID, "--generation", strconv.FormatInt(h.Generation, 10), "--operation-id", id}
}
func (e *Executor) HoldResume(ctx context.Context, q HoldResumeRequest) error {
	w, err := e.verifyHeldResume(ctx, q)
	if err != nil {
		return err
	}
	id, err := q.BeforeResume(ctx)
	if err != nil {
		return err
	}
	status, err := e.holdOperationStatus(ctx, q.Hold, id)
	if err != nil {
		return err
	}
	if status.Type == "result" || status.Type == "rerunning" {
		return nil
	}
	if status.Type != "held" || status.Generation != q.Hold.Generation {
		return notHeld(nil)
	}
	if err = e.holdDispatchReady(ctx, q); err != nil {
		return err
	}
	if err = e.foldHeldPatch(ctx, q, w); err != nil {
		return err
	}
	return e.dispatchHeld(ctx, q.Hold, id)
}
func (e *Executor) holdDispatchReady(ctx context.Context, q HoldResumeRequest) error {
	current, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	if terminalChild(current) {
		return notHeld(nil)
	}
	cycle, err := e.config.Runs.AssistCycle(ctx, stateport.HoldAction{RunID: current.ID, NodeID: q.Hold.NodeID, PodUID: q.Hold.PodUID, Cycle: &stateport.AssistCycleChange{Generation: q.Hold.Generation}})
	if err != nil {
		return err
	}
	if cycle.Outcome != "open" {
		return notHeld(nil)
	}
	return nil
}
func (e *Executor) dispatchHeld(ctx context.Context, h model.LiveHold, id string) error {
	output := &boundedOutput{limit: 64 << 10}
	err := e.config.Pods.Exec(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, "rerun", id), Out: &boundedOutput{limit: 4096}, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if err == nil && ok && holdReplyMatches(frame, h, id) {
		return nil
	}
	// Query the exact receipt after a lost reply. Never replay within recovery.
	status, statusErr := e.holdOperationStatus(ctx, h, id)
	if statusErr == nil && (status.Type == "result" || status.Type == "rerunning") {
		return nil
	}
	return publicerr.New(publicerr.Unavailable, "fix dispatch unknown", "Read the current hold before explicitly requesting another fix.", errors.Join(err, statusErr))
}
func (e *Executor) holdOperationStatus(ctx context.Context, h model.LiveHold, id string) (holdFrame, error) {
	output := &boundedOutput{limit: 1 << 20}
	err := e.config.Pods.Exec(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, "status", id), Out: &boundedOutput{limit: 4096}, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if err != nil || !ok || frame.Generation != h.Generation || frame.OperationID != id {
		return holdFrame{}, notHeld(err)
	}
	return frame, nil
}
func (e *Executor) verifyHeldResume(ctx context.Context, q HoldResumeRequest) (*wf.Workflow, error) {
	if err := e.verifyHold(ctx, q.Binding, q.Hold); err != nil {
		return nil, err
	}
	r, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return nil, err
	}
	w, err := e.unpacked(ctx, q.Binding)
	if err != nil {
		return nil, err
	}
	pods, err := e.resumePodList(ctx, w.Name)
	if err != nil {
		return nil, err
	}
	h := q.Hold
	e.queryHold(ctx, &h)
	if h.AvailabilityUnknown || h.State != "held" || h.Generation != q.Hold.Generation {
		return nil, notHeld(nil)
	}
	in := ResumeInput{Sealed: r.Admission, Workflow: w, Pods: pods, Now: e.config.Now()}
	if err = heldResumeEligibility(ctx, in, h); err != nil {
		return nil, err
	}
	return w, e.heldReceipts(ctx, r.ID, ResumeInput{Workflow: w, Pods: pods}, h)
}

func holdReplyMatches(frame holdFrame, h model.LiveHold, id string) bool {
	return frame.Generation == h.Generation && frame.OperationID == id && (frame.Type == "rerunning" || frame.Type == "result")
}

func heldResumeEligibility(ctx context.Context, in ResumeInput, h model.LiveHold) error {
	if err := inPodWindow(in.Workflow, in.Pods, h); err != nil {
		return err
	}
	if err := sameLiveSpec(in.Sealed.Workflow, in.Workflow); err != nil {
		return err
	}
	projected, err := Project(ctx, Projection{Plan: in.Sealed.Plan, Workflow: in.Workflow})
	if err != nil {
		return err
	}
	if _, _, err = inPodSteps(in.Sealed.Plan, projected.Steps, h); err != nil {
		return err
	}
	// Read native deadlines for the same attempt; no write extends either one.
	left, _ := inPodDeadline(in.Workflow, in.Pods, h, in.Now)
	if left == 0 || h.RemainingMS <= 0 {
		return resumeRefusal("hold expired", "native or hold deadline elapsed")
	}
	return nil
}
