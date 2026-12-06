package main

import (
	"context"
	"testing"
	"time"
)

// Startup shares the test's deadline; loaded race builds can take much longer
// than a fixed fixture budget. Unbounded test runs still need a hang watchdog.
func serverStartupContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline)
	}
	return context.WithTimeout(t.Context(), 2*time.Minute)
}
