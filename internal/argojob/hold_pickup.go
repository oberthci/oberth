package argojob

import (
	"context"
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// PickupHold opens the helper's assist window or applies a claim estimate.
// Passive observation and native listing only read status.
func (e *Executor) PickupHold(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold, expectS *int64) (time.Time, error) {
	if err := e.verifyHold(ctx, b, h); err != nil {
		return time.Time{}, err
	}
	if err := e.holdReleaseReadiness(ctx, b, h); err != nil {
		return time.Time{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	command := holdOperation(h, "pickup", "pickup")
	if expectS != nil {
		command = append(command, "--expect-s", strconv.FormatInt(*expectS, 10))
	}
	output := &boundedOutput{limit: 4096}
	err := e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: &boundedOutput{limit: 4096}, Err: output})
	frame, _, ok := holdReply(output.body.Bytes())
	if !ok || !completeHoldReply(frame, h, command, err) {
		return time.Time{}, execUnknown(err)
	}
	if frame.Type != "held" || !validHoldStatus(frame) {
		return time.Time{}, notHeld(err)
	}
	e.observeHoldClock(h, frame)
	applyHoldClock(&h, frame)
	if !h.OpenBy.IsZero() {
		return h.OpenBy, nil
	}
	return e.config.Now().UTC().Add(time.Duration(h.RemainingMS) * time.Millisecond), nil
}

// A granted pickup updates the cached clock, but an in-flight observer can
// overwrite it with an older snapshot. The pickup answer carries the granted end;
// passive lists reflect observer snapshots, without a read-after-claim guarantee.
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
