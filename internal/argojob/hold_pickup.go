package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// PickupHold grants the helper's assist window after an authorized log read.
// Observation and listing use status and never send this operation.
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
	return nil
}
