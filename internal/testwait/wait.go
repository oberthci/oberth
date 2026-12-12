// Package testwait supplies bounded waits and namespace prerequisites for test fixtures.
// Spec: docs/plans/c13-own-pipelines.md#check-tooling
package testwait

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"
)

// DeadlineEnv carries the outer test launcher's hard deadline into its child.
const DeadlineEnv = "OBERTH_TESTWAIT_DEADLINE"

// Context caps a fixture wait at two minutes and reserves time for diagnostics
// and cleanup before the test binary's hard timeout. A launcher may have spent
// part of that budget building the child test binary.
// Call outside synctest bubbles, whose timers use virtual time instead.
func Context(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	now := time.Now() //nolint:forbidigo // Fixture watchdogs follow the real test/launcher deadline.
	deadline, ok := effectiveDeadline(t.Deadline())
	return context.WithDeadline(t.Context(), waitDeadline(now, deadline, ok))
}

// Environment exports the earliest hard deadline for a nested test launcher.
// It transports the budget only; Context applies the cap and grace once.
func Environment(ctx context.Context) string {
	deadline, ok := effectiveDeadline(ctx.Deadline())
	if !ok {
		return DeadlineEnv + "="
	}
	return DeadlineEnv + "=" + strconv.FormatInt(deadline.UnixNano(), 10)
}

func effectiveDeadline(deadline time.Time, bounded bool) (time.Time, bool) {
	if stamp, err := strconv.ParseInt(os.Getenv(DeadlineEnv), 10, 64); err == nil {
		parent := time.Unix(0, stamp)
		if !bounded || parent.Before(deadline) {
			return parent, true
		}
	}
	return deadline, bounded
}

func waitDeadline(now, deadline time.Time, bounded bool) time.Time {
	cap := now.Add(2 * time.Minute)
	if !bounded {
		return cap
	}
	grace := max(deadline.Sub(now)/10, 10*time.Second)
	return minTime(cap, deadline.Add(-grace))
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
