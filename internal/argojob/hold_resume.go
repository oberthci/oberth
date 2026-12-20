package argojob

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"k8s.io/utils/clock"
)

// HoldResumeRequest reserves a receipt ID before preparing one explicit dispatch.
// BeforeDispatch records the intervention after all refusable preflight checks.
type HoldResumeRequest struct {
	CommitSource   []sourcecontract.Binding
	CommitDispatch func(context.Context, stateport.AssistCycleChange) error
	commitPatch    *stateport.AssistCycleChange
	ExportNote     func(string)
	Patch          string
	FromStep       string
	Binding        nativebinding.RunBinding
	Hold           model.LiveHold
	BeforeResume   func(context.Context) (string, error)
	BeforeDispatch func(context.Context) error
	// SecretPush refuses unless the caller may push to the run's ref; it is
	// asked only when a secret step would run in or after the repair.
	SecretPush func(context.Context) error
}

func holdOperation(h model.LiveHold, op, id string) []string {
	return []string{holdBinary, op, "--pod-uid", h.PodUID, "--generation", strconv.FormatInt(h.Generation, 10), "--operation-id", id}
}

// Only the shared hold check gets hold remedies; store, patch and dispatch errors keep their own.
func (e *Executor) HoldResume(ctx context.Context, q HoldResumeRequest) error {
	if _, busy := e.holdResumes.LoadOrStore(q.Binding.RunID, struct{}{}); busy {
		return holdActionError(resumeFinishing("another resume is in progress"))
	}
	defer e.holdResumes.Delete(q.Binding.RunID)
	if q.Hold.Generation < 1 {
		return holdActionError(notHeld(nil))
	}
	w, err := e.actionableHold(ctx, q.Binding, &q.Hold, q.SecretPush)
	if err != nil {
		return holdActionError(err)
	}
	if q.FromStep != "" {
		return e.resumeFromStep(ctx, q, w)
	}
	return e.resumeHeld(ctx, q, w)
}

func (e *Executor) resumeHeld(ctx context.Context, q HoldResumeRequest, w *wf.Workflow) error {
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
		return holdActionError(notHeld(nil))
	}
	if err = e.holdDispatchReady(ctx, q); err != nil {
		return err
	}
	if q.CommitDispatch != nil {
		return e.resumeHeldCommit(ctx, q, w, id)
	}
	if err = e.foldHeldPatch(ctx, q, w); err != nil {
		return err
	}
	if err = e.retainAssist(ctx, q, w); err != nil {
		return err
	}
	return e.dispatchHeld(ctx, q, id)
}
func (e *Executor) holdDispatchReady(ctx context.Context, q HoldResumeRequest) error {
	current, err := e.config.Runs.Run(ctx, q.Binding.RunID)
	if err != nil {
		return err
	}
	if terminalChild(current) {
		return holdActionError(resumeRefusal("run cannot resume", "run ended"))
	}
	if err := e.holdReleaseReadiness(ctx, q.Binding, q.Hold); err != nil {
		return err
	}
	cycle, err := e.config.Runs.AssistCycle(ctx, stateport.HoldAction{RunID: current.ID, NodeID: q.Hold.NodeID, PodUID: q.Hold.PodUID, Cycle: &stateport.AssistCycleChange{Generation: q.Hold.Generation}})
	if err != nil {
		return err
	}
	return stateport.CheckAssistCycleOpen(cycle)
}
func (e *Executor) dispatchHeld(ctx context.Context, q HoldResumeRequest, id string) error {
	if _, err := e.actionableHold(ctx, q.Binding, &q.Hold, q.SecretPush); err != nil {
		return holdActionError(err)
	}
	h := q.Hold
	command := holdOperation(h, "rerun", id)
	if q.commitPatch != nil {
		if err := e.holdDispatchReady(ctx, q); err != nil {
			return err
		}
		if err := q.CommitDispatch(ctx, *q.commitPatch); err != nil {
			return err
		}
		command = append(command, "--fix-sha", q.commitPatch.FixSHA)
	} else if err := q.BeforeDispatch(ctx); err != nil {
		return err
	}
	output := &boundedOutput{limit: 64 << 10}
	err := e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: &boundedOutput{limit: 4096}, Err: output})
	if holdRefusal(err) {
		return err
	}
	frame, _, ok := holdReply(output.body.Bytes())
	if err == nil && ok && holdReplyMatches(frame, h, id) {
		return nil
	}
	if refusal := holdInputRefusal(frame, h, id); refusal != nil {
		return refusal
	}
	return e.resolveHoldDispatch(ctx, q, id, err)
}

func (e *Executor) resolveHoldDispatch(ctx context.Context, q HoldResumeRequest, id string, cause error) error {
	h := q.Hold
	// Helper and controller waits share a budget; durable lookup keeps its reserve.
	recovery, cancel := holdDispatchRecovery(ctx)
	defer cancel()
	// Query the exact receipt after a lost reply. Never replay within recovery.
	status, statusErr := e.recoverHoldDispatch(recovery, q, id)
	if statusErr == nil && holdReplyMatches(status, h, id) {
		return nil
	}
	if statusErr == nil {
		if refusal := holdInputRefusal(status, h, id); refusal != nil {
			return refusal
		}
		if status.Type == "held" {
			return unknownHoldDispatch(cause, nil)
		}
	}
	recorded, recordErr := e.recordedHoldDispatch(ctx, recovery, q, id)
	if recorded {
		return nil
	}
	return unknownHoldDispatch(cause, errors.Join(statusErr, recordErr))
}

func unknownHoldDispatch(cause, recovery error) error {
	return publicerr.New(publicerr.Unavailable, "fix dispatch unknown", "Read the current hold before explicitly requesting another fix.", errors.Join(cause, recovery))
}

// Leave time for the service to checkpoint and return an unknown dispatch.
func holdDispatchRecovery(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := holdRecoveryTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub((clock.RealClock{}).Now())-holdRecordReserve)
	}
	return context.WithTimeout(ctx, budget)
}

func (e *Executor) recoverHoldDispatch(ctx context.Context, q HoldResumeRequest, id string) (holdFrame, error) {
	ctx, cancel := context.WithTimeout(ctx, holdRecoveryTimeout)
	defer cancel()
	retry, cancelRetry := context.WithTimeout(ctx, holdRecoveryGrace)
	defer cancelRetry()
	waiting := retry
	receiptTurn := e.config.TaskResults != nil
	for {
		if !waitHoldRecovery(waiting, holdRecoveryPoll) {
			return holdFrame{}, waiting.Err()
		}
		if receiptTurn {
			if recorded, _ := e.helperHoldDispatch(ctx, q, id); recorded {
				return holdFrame{Type: "result", Generation: q.Hold.Generation, OperationID: id}, nil
			}
			receiptTurn = false
			continue
		}
		receiptTurn = e.config.TaskResults != nil
		frame, err := e.holdOperationStatus(ctx, q.Hold, id)
		if err == nil && !frame.Checking {
			return frame, nil
		}
		if err == nil {
			waiting = ctx
		}
	}
}

// Cover the two-second sweep without turning an unavailable helper into a
// full scan timeout. A confirmed in-progress scan keeps its own longer bound.
const (
	holdRecordReserve   = time.Second
	holdRecoveryTimeout = 30 * time.Second
	holdRecoveryPoll    = 250 * time.Millisecond
	holdRecoveryGrace   = 2500 * time.Millisecond
)

func waitHoldRecovery(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func holdInputRefusal(frame holdFrame, h model.LiveHold, id string) error {
	if frame.Type != "refused" || !holdOperationMatches(frame, h, id) {
		return nil
	}
	if refusal := model.HoldGitInspectionError(frame.Refusal); refusal != nil {
		return refusal
	}
	reason := ""
	switch frame.Refusal {
	case "hold_source_unsealed":
		return assistpatch.Refuse("source capture required")
	case "hold_input_changed":
		reason = "input artifact changed"
	case "hold_input_timeout":
		reason = "input check timed out"
	case "hold_input_canceled":
		reason = "input check canceled"
	case "hold_inputs_unavailable":
		reason = "input artifacts unavailable"
	case "hold_source_changed":
		reason = "captured source changed"
	case "hold_commit_source":
		reason = "fix checkout unavailable"
	case "hold_processes_remain":
		return holdProcessReply(frame)
	default:
		return nil
	}
	err := publicerr.New(publicerr.InvalidTransition, reason, model.HoldAbandonRemedy, nil)
	err.ID, err.Detail = frame.Refusal, frame.Reason
	return err
}
func (e *Executor) holdOperationStatus(ctx context.Context, h model.LiveHold, id string) (holdFrame, error) {
	output := &boundedOutput{limit: 1 << 20}
	err := e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, "status", id), Out: &boundedOutput{limit: 4096}, Err: output})
	if holdRefusal(err) {
		return holdFrame{}, err
	}
	frame, _, ok := holdReply(output.body.Bytes())
	if !ok || err != nil && frame.Type != "refused" || !holdOperationMatches(frame, h, id) {
		return holdFrame{}, notHeld(err)
	}
	return frame, nil
}

// actionableHold checks live authority for inspection and resume. Discovery
// retains verified held rows even when eligibility refuses the action.
func (e *Executor) actionableHold(ctx context.Context, b nativebinding.RunBinding, h *model.LiveHold, pushRight func(context.Context) error) (*wf.Workflow, error) {
	if err := e.currentHold(ctx, b, h); err != nil {
		return nil, err
	}
	return e.holdEligibility(ctx, b, h, pushRight)
}

type holdEligibilityRequest struct {
	binding    nativebinding.RunBinding
	hold       *model.LiveHold
	observed   bool
	inspection bool
	offers     *rerunOffers // Only the observer publishes offers; actions plan their own step.
	// secretPush decides whether this caller's repair may reach a secret
	// step; observation offers the hold (offerSecretStep) and leaves that to
	// each action. Without it the repair is refused.
	secretPush func(context.Context) error
}

func (e *Executor) holdEligibility(ctx context.Context, b nativebinding.RunBinding, h *model.LiveHold, pushRight func(context.Context) error) (*wf.Workflow, error) {
	w, err := e.checkHoldEligibility(ctx, holdEligibilityRequest{binding: b, hold: h, secretPush: pushRight})
	return w, holdReadiness(err)
}

func (e *Executor) checkHoldEligibility(ctx context.Context, q holdEligibilityRequest) (*wf.Workflow, error) {
	b, h := q.binding, q.hold
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return nil, err
	}
	if terminalChild(r) {
		return nil, resumeRefusal("run cannot resume", "run ended")
	}
	if err := e.holdCycleReadiness(ctx, b, *h); err != nil {
		return nil, err
	}
	if h.ReadinessError != nil {
		return nil, h.ReadinessError
	}
	w, err := e.unpackedHold(ctx, b)
	if err != nil {
		return nil, err
	}
	pods, err := e.resumePodList(ctx, w.Name)
	if err != nil {
		return nil, err
	}
	in := ResumeInput{Sealed: r.Admission, Workflow: w, Pods: pods, Now: e.config.Now(), holdSnapshot: q.observed}
	if left, _ := inPodDeadline(w, pods, *h, in.Now); left >= 0 {
		if left < h.RemainingMS {
			h.ClockReason = "native deadline"
			h.OpenBy = in.Now.Add(time.Duration(left) * time.Millisecond)
		}
		h.RemainingMS, h.OpenedMS = min(h.RemainingMS, left), min(h.OpenedMS, left)
	}
	if err = heldResumeEligibility(ctx, in, *h, q.secretPush); err != nil {
		return nil, err
	}
	return w, e.holdReceiptEligibility(ctx, q, in, r)
}

func (e *Executor) holdReceiptEligibility(ctx context.Context, q holdEligibilityRequest, in ResumeInput, r stateport.Run) error {
	h := q.hold
	if q.inspection {
		return nil
	}
	if err := e.heldReceipts(ctx, r.ID, in, *h); err != nil {
		return err
	}
	h.RerunFrom = q.offers.steps(ctx, in.Workflow, fromStepInput{plan: r.Admission.Plan, hold: *h, templates: r.Admission.Templates})
	return nil
}

func (e *Executor) holdCycleReadiness(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if err := e.holdReleaseReadiness(ctx, b, h); err != nil {
		return err
	}
	cycle, err := e.config.Runs.AssistCycle(ctx, stateport.HoldAction{RunID: b.RunID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{Generation: h.Generation}})
	if err != nil {
		if publicerr.Classify(err).Code() == publicerr.NotFound {
			return nil
		}
		return err
	}
	if err := stateport.CheckAssistCycleOpen(cycle); err != nil {
		return changedHold(publicerr.Classify(err).Reason(), err)
	}
	return nil
}

func (e *Executor) currentHold(ctx context.Context, b nativebinding.RunBinding, h *model.LiveHold) error {
	if err := e.verifyHold(ctx, b, *h); err != nil {
		return err
	}
	generation := h.Generation
	live := *h
	live.AvailabilityUnknown = false
	err := e.queryHold(ctx, &live)
	*h = live
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if live.AvailabilityUnknown {
		return changedHold("hold status unavailable", nil)
	}
	if live.State != "held" {
		return changedHold("hold is "+live.State, nil)
	}
	if generation > 0 && live.Generation != generation {
		return changedHold("hold generation changed", nil)
	}
	return nil
}

func holdOperationMatches(frame holdFrame, h model.LiveHold, id string) bool {
	return frame.Generation == h.Generation && frame.OperationID == id
}

func holdReplyMatches(frame holdFrame, h model.LiveHold, id string) bool {
	return holdOperationMatches(frame, h, id) && (frame.Type == "rerunning" || frame.Type == "result")
}

func heldResumeEligibility(ctx context.Context, in ResumeInput, h model.LiveHold, pushRight func(context.Context) error) error {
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
	_, _, secret, err := inPodSteps(in.Sealed.Plan, projected.Steps, h)
	if err != nil {
		return err
	}
	// Read native deadlines for the same attempt; no write extends either one.
	left, tooShort := inPodDeadline(in.Workflow, in.Pods, h, in.Now)
	if left == 0 || h.RemainingMS <= 0 {
		return resumeRefusal("hold expired", "native or hold deadline elapsed")
	}
	if tooShort {
		return nativeDeadlineRefusal(left)
	}
	if secret {
		return secretStepRepair(ctx, pushRight)
	}
	return nil
}

// deadlineDetail is one sentence about this hold, whole in any display.
func deadlineDetail(leftMS int64) string {
	left := fmt.Sprintf("%d s", (max(0, leftMS)+999)/1000)
	if leftMS >= 2*60*1000 {
		left = fmt.Sprintf("%d min", leftMS/(60*1000))
	}
	return "Only " + left + " remain before the native deadline; push the fix in a commit, with a longer activeDeadlineSeconds if needed."
}

func (e *Executor) holdReleaseReadiness(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	state, err := e.config.Runs.HoldRelease(ctx, stateport.HoldAction{RunID: b.RunID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: b.Workflow.UID, Generation: h.Generation}})
	if err != nil {
		return err
	}
	if err := stateport.CheckHoldRelease(state); err != nil {
		return &holdRecoveryError{err, holdRelease}
	}
	return nil
}

func nativeDeadlineRefusal(left int64) error {
	e := publicerr.New(publicerr.InvalidTransition, model.HoldDeadlineReason, "Release hold; increase run or step deadline before a new push; assist TTL cannot extend it.", nil)
	e.Detail = deadlineDetail(left)
	return &holdRecoveryError{e, holdRelease}
}
