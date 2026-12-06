package argowatch_test

import (
	"context"
	"testing"
	"time"
)

func watchStartupContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline)
	}
	return context.WithTimeout(t.Context(), 2*time.Minute)
}
