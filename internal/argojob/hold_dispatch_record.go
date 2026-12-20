package argojob

import (
	"context"
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"k8s.io/utils/clock"
)

func (e *Executor) resolveHoldDispatch(ctx context.Context, q HoldResumeRequest, id string, cause error) error {
	// The recovery read has its own budget inside the caller's deadline.
	recovery, cancel := holdDispatchRecovery(ctx)
	defer cancel()
	recorded, status, err := e.recoverHoldDispatch(recovery, q, id)
	if err != nil {
		return err
	}
	if recorded {
		e.refreshDispatchHold(q.Hold, holdFrame{Type: "rerunning"})
		return nil
	}
	recorded, ended, recordErr := e.durableHoldDispatch(ctx, q, id)
	switch {
	case recorded:
		status = holdFrame{Type: "rerunning"}
	case ended:
		status = holdFrame{}
	}
	e.refreshDispatchHold(q.Hold, status)
	if recorded {
		return nil
	}
	state := "no receipt"
	if status.Type == "held" {
		state = "helper still held"
	}
	e.config.Logger.Warn("hold dispatch unconfirmed", "run", q.Binding.RunID, "receipt", state)
	remedy := "Run oberth run wait " + q.Binding.RunID + " --until held and do not send the patch again."
	return publicerr.New(publicerr.Unavailable, "resume recorded without dispatch proof", remedy, errors.Join(cause, recordErr))
}

// Leave time for the service to checkpoint and return an unknown dispatch.
func holdDispatchRecovery(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := holdRecoveryTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub((clock.RealClock{}).Now())-holdRecordReserve)
	}
	return context.WithTimeout(ctx, budget)
}

// Recovery only reads receipts. Pace native calls with the existing polling
// interval, giving the controller most turns when the helper goes silent.
func (e *Executor) recoverHoldDispatch(ctx context.Context, q HoldResumeRequest, id string) (bool, holdFrame, error) {
	clock := clock.RealClock{}
	grace := clock.Now().Add(holdRecoveryGrace)
	var status holdFrame
	for turn := 0; waitHoldRecovery(ctx, holdRecoveryPoll); turn++ {
		read := holdDispatchRead{turn: turn, native: status.Type != "held" && !clock.Now().Before(grace)}
		receipt, err := e.readHoldDispatch(ctx, q, id, read)
		if err != nil {
			return false, holdFrame{}, err
		}
		if receipt.helper {
			status = receipt.frame
		}
		if receipt.taken || receipt.gone {
			return receipt.taken, holdFrame{}, nil
		}
		// Check the durable cycle while either native source is still pending.
		// The caller's reserve also permits a final read after expiry.
		if turn%4 == 0 && ctx.Err() == nil {
			if recorded, ended, _ := e.durableHoldDispatch(ctx, q, id); ended {
				return recorded, holdFrame{}, nil
			}
		}
	}
	return false, status, nil
}

type holdDispatchRead struct {
	turn   int
	native bool
}

type holdDispatchReceipt struct {
	frame               holdFrame
	taken, gone, helper bool
}

func (e *Executor) readHoldDispatch(ctx context.Context, q HoldResumeRequest, id string, read holdDispatchRead) (holdDispatchReceipt, error) {
	helperTurn := 0
	if e.config.TaskResults != nil {
		helperTurn = 3
	}
	switch {
	case e.config.TaskResults != nil && read.turn%2 == 0:
		taken, _ := e.helperHoldDispatch(ctx, q, id)
		return holdDispatchReceipt{taken: taken}, nil
	case read.native && read.turn%4 != helperTurn:
		return e.controllerDispatchReceipt(ctx, q, id), nil
	default:
		frame, err := e.holdOperationStatus(ctx, q.Hold, id)
		if err != nil {
			return holdDispatchReceipt{helper: true}, nil
		}
		if frame.Type == "closed" {
			receipt := e.controllerDispatchReceipt(ctx, q, id)
			// A closed helper can precede the controller's terminal receipt.
			receipt.helper = true
			return receipt, nil
		}
		receipt := holdDispatchReceipt{helper: true, frame: frame, taken: holdReplyMatches(frame, q.Hold, id)}
		return receipt, holdInputRefusal(frame, q.Hold, id)
	}
}

func (e *Executor) controllerDispatchReceipt(ctx context.Context, q HoldResumeRequest, id string) holdDispatchReceipt {
	results, open, err := e.holdDispatchResults(ctx, q, nil)
	return holdDispatchReceipt{taken: matchingHoldDispatch(results, q.Hold.Generation, id), gone: err == nil && !open}
}

func (e *Executor) durableHoldDispatch(ctx context.Context, q HoldResumeRequest, id string) (bool, bool, error) {
	h := q.Hold
	// Bound the lookup separately, leaving the rest for the service checkpoint.
	budget := holdRecordReserve / 2
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub((clock.RealClock{}).Now())/2)
	}
	record, cancel := context.WithTimeout(ctx, budget)
	cycle, err := e.config.Runs.AssistCycle(record, patchCycleQuery(q))
	cancel()
	if err == nil && cycle.NativeUID == q.Binding.Workflow.UID && cycle.Generation == h.Generation && fmt.Sprintf("cycle-%d", cycle.Sequence) == id && cycle.FinishedAt != nil {
		if cycle.Exit != nil {
			result := model.HoldResult{Generation: cycle.Generation, OperationID: id, Outcome: cycle.Outcome, ExitCode: *cycle.Exit}
			if matchingHoldDispatch([]model.HoldResult{result}, h.Generation, id) && validHoldResult(result, h.Generation) {
				return true, true, nil
			}
		}
		return false, true, nil
	}
	return false, false, err
}
