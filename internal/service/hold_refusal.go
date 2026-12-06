package service

import (
	"context"
	"errors"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Preserve the deliberately public reason, never private native error prose.
func holdRefusalReason(err error) string {
	e := publicerr.Classify(err)
	switch e.Code() {
	case publicerr.InvalidInput, publicerr.Ambiguous, publicerr.InvalidTransition, publicerr.NotFound, publicerr.Conflict:
		if stateport.ValidHoldRefusalReason(e.Reason()) {
			return e.Reason()
		}
	}
	return ""
}

func (s *Service) recordHoldRefusal(ctx context.Context, a stateport.Action, q stateport.HoldRefusal, cause error) error {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return cause
	}
	q.Reason = holdRefusalReason(cause)
	if q.Reason == "" {
		return cause
	}
	err := s.c.HoldStore.RefuseHold(ctx, a, q)
	return errors.Join(cause, err)
}
