//go:build linux

package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestComposedWholeRunLogWaitsAcrossRestartAndCancellation(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(map[bool]string{false: "restart then finish", true: "cancel while queued"}[cancelled], func(t *testing.T) {
			checkComposedWholeRunLog(t, cancelled)
		})
	}
}

//nolint:contextcheck // Server lifecycle is independent of the client's request contexts.
func checkComposedWholeRunLog(t *testing.T, cancelled bool) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	stop, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	if output, err := f.pushResult(t, "refs/heads/log-whole", "-o", "oberth.run=1"); err != nil {
		t.Fatal(output, err)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	app, out, diagnostic := f.revokeApplication(t)
	phase, waits := 0, 0
	app.config.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if phase == 1 {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		}
		return f.listener(f.config.Listen.HTTPS).dial(ctx, network, address)
	}
	app.config.Wait = func(context.Context, time.Duration) error {
		waits++
		if waits > 4 {
			return context.Canceled
		}
		requireEmptyRunLog(t, out.String())
		if cancelled {
			f.requestCancellation(t, run, false)
			f.finishCancellationRun(t, run, false)
			return nil
		}
		switch phase {
		case 0:
			stopCursorServer(t, stop, done)
			phase = 1
		case 1:
			f.restartChannels(t)
			_, restarted := f.run(t)
			f.checkStarting(t, restarted)
			f.waitStarted(t, restarted)
			phase = 2
		case 2:
			f.deliverSource(t, run)
			capture := f.pendingNativeLog(t, run, "first output\n")
			capture()
			f.finishNative(t, run)
			f.waitLogProjection(t)
			phase = 3
		}
		return nil
	}
	code, text := app.run(t.Context(), []string{"log", run.ID}), diagnostic.String()
	if !cancelled {
		text = withoutReconnectNotice(text)
	}
	checkCursorLogEnd(t, code, text)
	checkComposedWholeRunLogOutput(t, cancelled, waits, out.String())
}

func checkComposedWholeRunLogOutput(t *testing.T, cancelled bool, waits int, text string) {
	t.Helper()
	if cancelled {
		if waits != 1 || !strings.Contains(text, "build: step skipped\n") || !strings.Contains(text, "result: cancelled by install-admin\n") {
			t.Fatal(waits, text)
		}
		return
	}
	if waits != 3 || strings.Count(text, "== build ==\nfirst output\n") != 1 || !strings.Contains(text, "result: passed\n") {
		t.Fatal(waits, text)
	}
}
