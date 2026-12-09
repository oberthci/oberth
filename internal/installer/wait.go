package installer

import (
	"context"
	"errors"
	"time"
)

// ReadinessTimeout matches the server startup probe allowance for migration.
const ReadinessTimeout = 30 * time.Minute

func (e *Engine) waitReady(ctx context.Context, p Profile, previousURL string, rollout *serverRollout) error {
	var last error
	for {
		if err := ctx.Err(); err != nil {
			return readinessFailure(err, last)
		}
		if err := e.checkServerRollout(ctx, rollout); err != nil {
			return err
		}
		probeContext, cancel := e.rolloutStepContext(ctx, rollout)
		err := e.probeRollout(probeContext, p, rollout)
		cancel()
		if err := e.checkRolloutDeadline(ctx, rollout); err != nil {
			return err
		}
		last = err
		// A connection attempt can time out while the rollout still has time.
		// The readiness context and native rollout progress bound the wait.
		if ctx.Err() != nil {
			return readinessFailure(ctx.Err(), last)
		}
		if err == nil {
			return nil
		}
		if !e.rolloutPending(err, p, previousURL, rollout != nil) {
			return err
		}
		pauseContext, cancel := e.rolloutStepContext(ctx, rollout)
		err = e.pause(pauseContext)
		expired := pauseContext.Err() != nil && ctx.Err() == nil
		cancel()
		if expired {
			continue
		}
		if err != nil {
			return readinessFailure(err, last)
		}
	}
}

func (e *Engine) rolloutPending(err error, p Profile, previousURL string, upgrading bool) bool {
	var refusal *Problem
	if !errors.As(err, &refusal) {
		return false
	}
	switch refusal.Code {
	case "starting", "connect", "ready-version":
		return true
	case "tls":
		return upgrading || e.previousServerCertificate(err, p, previousURL)
	}
	return false
}

func readinessFailure(cause, last error) error {
	var refusal *Problem
	if errors.Is(cause, context.DeadlineExceeded) && errors.As(last, &refusal) && refusal.Code == "ready-version" {
		return described("version-timeout", cause, refusal.Detail)
	}
	return problem("timeout", cause)
}

func (e *Engine) probeReady(ctx context.Context, p Profile) error {
	probe, cancel := context.WithTimeout(ctx, targetProbe)
	defer cancel()
	return e.CheckEndpoint(probe, p)
}

// pause is one step of the readiness wait; an injected Pause replaces it in tests.
func (e *Engine) pause(ctx context.Context) error {
	if e.Pause != nil {
		return e.Pause(ctx)
	}
	return pauseReady(ctx)
}
func pauseReady(ctx context.Context) error {
	timer := time.NewTimer(250 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (e *Engine) probeRollout(ctx context.Context, p Profile, rollout *serverRollout) error {
	if err := e.probeReady(ctx, p); err != nil {
		return err
	}
	if rollout == nil {
		return nil
	}
	err := e.checkServerImage(ctx, rollout.namespace, rollout.imageDigest)
	if ctx.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded) {
		return problem("starting", err)
	}
	return err
}
