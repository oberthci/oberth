package installer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"k8s.io/utils/clock"
)

func TestGrantOverrideProbesAcrossOutageWindow(t *testing.T) {
	for _, mode := range []string{"down", "recovered", "slow", "http-error", "cancel-wait", "cancel-probe"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				testGrantOutageWindow(t, mode)
			})
		})
	}
}

func testGrantOutageWindow(t *testing.T, mode string) {
	timeline := clock.RealClock{}
	started := timeline.Now()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var attempts []time.Duration
	warned := false
	offline := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	m := Maintenance{ForceDowngradeWithoutGrantCheck: true}
	m.DowngradeWarning = func(string) error { warned = true; return nil }
	m.LiveState = func(ctx context.Context) (stateport.Options, error) {
		attempts = append(attempts, timeline.Now().Sub(started))
		if err := outageProbeResponse(ctx, mode, cancel); err != nil {
			return stateport.Options{}, err
		}
		if mode == "recovered" && len(attempts) > 1 {
			return stateport.Options{}, nil
		}
		return stateport.Options{}, offline
	}
	err := m.unreadableGrantDowngrade(ctx, "v0.30.27", offline)
	if mode == "down" {
		assertOutageProbes(t, attempts, warned, err)
		return
	}
	if err == nil || warned || len(attempts) > 2 {
		t.Fatal("readable or cancelled server authorized override", attempts, warned, err)
	}
}

func assertOutageProbes(t *testing.T, attempts []time.Duration, warned bool, err error) {
	t.Helper()
	if err != nil || !warned || !slices.Equal(attempts, []time.Duration{0, 10 * time.Second, 30 * time.Second}) {
		t.Fatal("override did not require a sustained outage", attempts, warned, err)
	}
}

func outageProbeResponse(ctx context.Context, mode string, cancel context.CancelFunc) error {
	switch mode {
	case "slow":
		call, stop := context.WithTimeout(ctx, time.Millisecond)
		defer stop()
		<-call.Done()
		return call.Err()
	case "http-error":
		return publicerr.New(publicerr.Unavailable, "Server error.", "Retry later.", nil)
	case "cancel-wait":
		time.AfterFunc(time.Second, cancel)
	case "cancel-probe":
		cancel()
	}
	return nil
}

func TestUnreadableServerRequiresSpecificDialFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"refused", syscall.ECONNREFUSED, true},
		{"no-network-route", syscall.ENETUNREACH, true},
		{"no-host-route", syscall.EHOSTUNREACH, true},
		{"dns", &net.DNSError{Err: "no such host", IsNotFound: true}, true},
		{"dns-timeout", &net.DNSError{Err: "lookup timed out", IsTimeout: true}, false},
		{"deadline", context.DeadlineExceeded, false},
		{"cancelled", context.Canceled, false},
		{"dial-timeout", syscall.ETIMEDOUT, false},
		{"reset", syscall.ECONNRESET, false},
		{"unknown-dial", errors.New("connection refused"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("request: %w", &net.OpError{Op: "dial", Net: "tcp", Err: tc.err})
			if got := unreadableServer(err); got != tc.want {
				t.Fatalf("unreadable=%v, want %v: %v", got, tc.want, err)
			}
		})
	}
	for _, err := range []error{nil, context.DeadlineExceeded, syscall.ECONNREFUSED, &net.OpError{Op: "read", Err: syscall.ECONNREFUSED}} {
		if unreadableServer(err) {
			t.Fatal("non-dial failure authorized override", err)
		}
	}
}
