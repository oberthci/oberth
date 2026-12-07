package sourcedelivery

import (
	"context"
	"errors"
	"io"

	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// Lookup gets its own phase after authentication and delivery registration.
// Only the total delivery deadline is terminal and may create a receipt.
func (s *Server) lookupRun(ctx context.Context, caller Caller, id string) (Run, error) {
	phase, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	started := s.config.Now()
	run, err := s.config.Run(phase, id)
	if err == nil {
		return run, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return run, &terminalFailure{s.recordFailure(ctx, caller, started, err)}
	}
	if errors.Is(phase.Err(), context.DeadlineExceeded) {
		return run, &Failure{Code: "unavailable", Reason: "other"}
	}
	return run, err
}

func (s *Server) recordFailure(ctx context.Context, caller Caller, started time.Time, cause error) error {
	if errors.Is(ctx.Err(), context.Canceled) || s.config.RecordFailure == nil {
		return cause
	}
	var f *Failure
	if errors.As(cause, &f) {
		return cause
	}
	var p *publicerr.Error
	if errors.As(cause, &p) && p.Code() != publicerr.Unavailable && p.Code() != publicerr.Invariant && p.Code() != publicerr.SchemaRefused {
		return cause
	}
	return errors.Join(cause, s.config.RecordFailure(deliveryContext(ctx), caller, started))
}

type terminalFailure struct{ error }

func (e *terminalFailure) Unwrap() error { return e.error }

type failureReader struct {
	io.ReadCloser
	fail func(error) error
}

func (r *failureReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = r.fail(err)
	}
	return n, err
}

func (r *failureReader) Close() error {
	if err := r.ReadCloser.Close(); err != nil {
		return r.fail(err)
	}
	return nil
}
