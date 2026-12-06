package main

import (
	"context"
	"testing"
	"time"
)

// waitReady keeps the event, early-exit, timeout and diagnostic rules together.
//
//nolint:revive // Passing the two channels and their trace directly keeps fixture call sites readable.
func waitReady[T any](t *testing.T, ctx context.Context, ready <-chan struct{}, done <-chan T, trace *serverTrace) time.Duration {
	t.Helper()
	started := time.Now() //nolint:forbidigo // Measure the fixture wait independently of injected product clocks.
	select {
	case <-ready:
	case result := <-done:
		t.Fatalf("server stopped before ready after %s: %v; trace: %s", time.Since(started), result, trace.String()) //nolint:forbidigo // Timeout diagnostics report elapsed test time.
	case <-ctx.Done():
		t.Fatalf("not ready after %s: %v; trace: %s", time.Since(started), ctx.Err(), trace.String()) //nolint:forbidigo // Timeout diagnostics report elapsed test time.
	}
	return time.Since(started) //nolint:forbidigo // Preserve elapsed time for subsequent readiness assertions.
}
