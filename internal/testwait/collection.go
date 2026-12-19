package testwait

import (
	"context"
	"errors"
	"testing"
	"time"
)

// CollectionWindow is a collection test's own deadline: a quarter of the time
// left before the test binary's hard deadline. The real read limiter paces
// collection and load stretches it, so no fixed window fits every run; a
// broken test still fails long before the binary times out, with time left to
// say why. Call it outside synctest bubbles and pass the result in.
func CollectionWindow(t *testing.T) time.Duration {
	t.Helper()
	deadline, ok := effectiveDeadline(t.Deadline())
	if !ok {
		t.Fatal("collection requires an outer test deadline")
	}
	return time.Until(deadline) / 4 //nolint:forbidigo // The window follows the real test deadline.
}

// Collection bounds a collection test by its CollectionWindow.
func Collection(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return CollectionFor(t, CollectionWindow(t))
}

// CollectionFor bounds a collection by window and fails the test when the
// window ends before the test's own stop signal, so no test passes without
// the signal it waits for. Inside a synctest bubble the window is virtual time.
func CollectionFor(t *testing.T, window time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), window)
	t.Cleanup(func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Errorf("collection window (%s, a quarter of the time left before the test deadline) expired before its stop signal", window.Round(time.Millisecond))
		}
	})
	return ctx, cancel
}
