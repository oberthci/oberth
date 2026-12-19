package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// PickupHold grants the helper's assist window after an authorized agent read.
// Passive observation and native listing only read status.
func (e *Executor) PickupHold(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if err := e.verifyHold(ctx, b, h); err != nil {
		return err
	}
	if err := e.holdReleaseReadiness(ctx, b, h); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	command := holdOperation(h, "pickup", "logs")
	output := &boundedOutput{limit: 4096}
	err := e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: &boundedOutput{limit: 4096}, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if !ok || !completeHoldReply(frame, h, command, err) {
		return execUnknown(err)
	}
	if frame.Type != "held" || !validHoldStatus(frame) {
		return notHeld(err)
	}
	e.observeHoldClock(h, frame)
	return nil
}

// A granted pickup replaces the notice window at once; the next read must not
// wait for a probe to see the deadline that applies.
func (e *Executor) observeHoldClock(h model.LiveHold, frame holdFrame) {
	e.holdMu.Lock()
	defer e.holdMu.Unlock()
	for key, memo := range e.holdObservations {
		for _, observed := range []*model.LiveHold{&memo.hold, &memo.published} {
			if sameHoldCandidate(*observed, h) && observed.Generation == frame.Generation {
				applyHoldClock(observed, frame)
			}
		}
		e.holdObservations[key] = memo
	}
}
