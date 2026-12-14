package argojob

import (
	"context"
	"errors"
)

// Retain the worker's existing cancellation signal across operation deadlines.
type observationLifetimeKey struct{}

func observationCanceledByShutdown(ctx context.Context, err error) bool {
	lifetime, ok := ctx.Value(observationLifetimeKey{}).(context.Context)
	return ok && lifetime.Err() == context.Canceled && ctx.Err() == context.Canceled && onlyObservationCancellation(err)
}

// A joined retry or recovery error may also contain an independent failure.
func onlyObservationCancellation(err error) bool {
	switch cause := err.(type) { //nolint:errorlint // Walk each immediate unwrap edge; errors.As can skip joined failures.
	case interface{ Unwrap() []error }:
		children := cause.Unwrap()
		for _, child := range children {
			if !onlyObservationCancellation(child) {
				return false
			}
		}
		return len(children) > 0
	case interface{ Unwrap() error }:
		return onlyObservationCancellation(cause.Unwrap())
	default:
		return errors.Is(err, context.Canceled)
	}
}
