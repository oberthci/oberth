package argojob

import (
	"context"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func holdAvailability(h *model.LiveHold, err error) {
	h.Actionable = err == nil
	h.Reason, h.Detail, h.Remedy = "", "", ""
	if err != nil {
		p := publicerr.Classify(holdActionError(err))
		h.Reason, h.Detail, h.Remedy = holdListingReason(err), p.Detail, p.Remedy()
		if h.AvailabilityUnknown {
			h.Reason = "availability unknown"
		}
	}
}

func (e *Executor) observeHoldAvailability(ctx context.Context, t *tracking, h *model.LiveHold) {
	_, err := e.holdEligibility(ctx, t.binding, *h)
	holdAvailability(h, err)
	key := h.NodeID + "/" + h.PodUID + "/" + strconv.FormatInt(h.Generation, 10)
	diagnostic := h.Reason + "/" + h.Detail
	if t.holdReasons == nil {
		t.holdReasons = map[string]string{}
	}
	if t.holdReasons[key] != diagnostic {
		e.config.Logger.Info("hold availability", "run", h.RunID, "workflow", t.binding.Workflow.Name, "node", h.NodeID, "pod", h.PodName, "generation", h.Generation, "step", h.Step, "reason", h.Reason, "detail", h.Detail, "remedy", h.Remedy)
		t.holdReasons[key] = diagnostic
	}
	e.updateHoldClock(ctx, h, err)
}

// Listing is read-only. Only the native observer controls the helper clock.
func (e *Executor) updateHoldClock(ctx context.Context, h *model.LiveHold, err error) {
	if !holdWaiting(err) && !h.TTLPaused {
		return
	}
	r, readErr := e.config.Runs.Run(ctx, h.RunID)
	if readErr != nil {
		e.logError(ctx, h.RunID, readErr)
		return
	}
	lease := int64(0)
	if r.Origin.AssistDefault && holdWaiting(err) {
		lease = holdWaitLease.Milliseconds()
	}
	if lease == 0 && !h.TTLPaused {
		return
	}
	e.setHoldWait(ctx, h, lease)
}

func (e *Executor) setHoldWait(ctx context.Context, h *model.LiveHold, lease int64) {
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	command := append(holdOperation(*h, "wait", "siblings"), "--timeout-ms", strconv.FormatInt(lease, 10))
	output := &boundedOutput{limit: 4096}
	waitErr := e.config.Pods.Exec(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: &boundedOutput{limit: 4096}, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if waitErr != nil || !ok || frame.Type != "held" || frame.Generation != h.Generation || frame.OperationID != "siblings" {
		e.config.Logger.Warn("hold clock update failed", "run", h.RunID, "node", h.NodeID, "pod", h.PodName, "error", waitErr, "valid_reply", ok)
		return
	}
	h.RemainingMS, h.TTLPaused = frame.RemainingMS, frame.TTLPaused
}
