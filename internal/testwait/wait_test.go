package testwait

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestContextReservesGraceFromEarlierLauncherDeadline(t *testing.T) {
	parent := time.Now().Add(time.Minute) //nolint:forbidigo // Model a real launcher with less time than the child binary.
	if deadline, ok := t.Deadline(); ok && deadline.Add(-time.Second).Before(parent) {
		parent = deadline.Add(-time.Second)
	}
	t.Setenv(DeadlineEnv, strconv.FormatInt(parent.UnixNano(), 10))
	ctx, cancel := Context(t)
	defer cancel()
	got, ok := ctx.Deadline()
	if !ok || !got.Equal(parent.Add(-10*time.Second)) {
		t.Fatalf("wait deadline = %s; want launcher deadline minus ten seconds: %s", got, parent)
	}
	outer, stop := context.WithTimeout(t.Context(), time.Hour)
	defer stop()
	if got := Environment(outer); got != DeadlineEnv+"="+strconv.FormatInt(parent.UnixNano(), 10) {
		t.Fatalf("nested launcher extended the earlier parent budget: %s", got)
	}
}

func TestEnvironmentUsesNewEarlierDeadline(t *testing.T) {
	t.Setenv(DeadlineEnv, "invalid")
	deadline := time.Unix(1800000000, 0)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()
	if got := strings.TrimPrefix(Environment(ctx), DeadlineEnv+"="); got != strconv.FormatInt(deadline.UnixNano(), 10) {
		t.Fatalf("launcher deadline = %s; want %s", got, deadline)
	}
}

func TestWaitDeadlineReservesDiagnosticsAndCapsHangs(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		name      string
		remaining time.Duration
		bounded   bool
		want      time.Duration
	}{
		{"unbounded", 0, false, 2 * time.Minute},
		{"long test capped", time.Hour, true, 2 * time.Minute},
		{"sixty seconds", time.Minute, true, 50 * time.Second},
		{"minimum grace", 100 * time.Second, true, 90 * time.Second},
		{"proportional grace", 120 * time.Second, true, 108 * time.Second},
		{"cap after grace", 200 * time.Second, true, 2 * time.Minute},
		{"short budget already reserved", 5 * time.Second, true, -5 * time.Second},
		{"expired", -time.Second, true, -11 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := waitDeadline(now, now.Add(tc.remaining), tc.bounded)
			if !got.Equal(now.Add(tc.want)) {
				t.Fatalf("wait deadline = %s; want %s", got.Sub(now), tc.want)
			}
		})
	}
}
