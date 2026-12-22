package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTimeoutCleanupDiagnosticBackpressure(t *testing.T) {
	for _, phase := range []string{"original", "rerun"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkTimeoutCleanupDiagnostic(t, phase) })
		})
	}
}

func checkTimeoutCleanupDiagnostic(t *testing.T, phase string) {
	t.Helper()
	r, _ := portableTimeoutRuntime(t)
	w := &blockedHoldDiagnostic{match: "cleanup stalled", started: make(chan struct{}), release: make(chan struct{}), initial: make(chan struct{}, 1)}
	defer close(w.release)
	r.streams = HoldIO{Out: io.Discard, Err: w}
	c := holdConfig{uid: "uid", ttl: time.Minute, notice: time.Minute}
	result := holdCommandResult{code: 124, timedOut: true, cleanupErr: errors.New("cleanup stalled"), request: fixRequest(1, "cleanup")}
	ended := make(chan int, 1)
	if phase == "original" {
		go func() { ended <- r.finishOriginal(t.Context(), c, result, false) }()
	} else {
		r.server = &holdServer{}
		r.after = func(time.Duration) <-chan time.Time { return nil }
		go func() { ended <- r.hold(t.Context(), c, 7, w) }()
		synctest.Wait()
		r.server.owner.Load().completed <- result
	}
	synctest.Wait()
	select {
	case <-w.started:
	default:
		t.Error("cleanup diagnostic lost")
	}
	select {
	case code := <-ended:
		if code != 124 {
			t.Error("cleanup lost timeout exit", code)
		}
	default:
		t.Fatal("timeout cleanup completion waited for diagnostic sink")
	}
	if phase == "rerun" {
		assertTimeoutCleanupReceipt(t, r)
	}
}

func assertTimeoutCleanupReceipt(t *testing.T, r holdRuntime) {
	t.Helper()
	o := r.server.owner.Load()
	o.mu.Lock()
	if !o.closed || !o.scanStatus.Load().closed || o.endReason != "timeout cleanup failed" || o.results[1].ExitCode != 124 {
		t.Error("terminal cleanup receipt lost", o.closed, o.endReason, o.results[1])
	}
	o.unlock()
	body, err := os.ReadFile(filepath.Join(r.root, "result.json"))
	var saved holdTerminalResult
	if err != nil || json.Unmarshal(body, &saved) != nil || saved.Result == nil || saved.Result.ExitCode != 124 || saved.Reason != "timeout cleanup failed" {
		t.Error("cleanup receipt was not saved before sink completion", string(body), err)
	}
}

type blockedHoldDiagnostic struct {
	match   string
	started chan struct{}
	release chan struct{}
	initial chan struct{}
}

func (w *blockedHoldDiagnostic) Write(p []byte) (int, error) {
	if strings.Contains(string(p), w.match) {
		close(w.started)
		<-w.release
	}
	select {
	case w.initial <- struct{}{}:
	default:
	}
	return len(p), nil
}

func TestHoldDiagnosticBackpressureCannotDelayExpiry(t *testing.T) {
	for _, phase := range []string{"command exited", "fix command failed", "hold expired"} {
		t.Run(phase, func(t *testing.T) {
			checkBlockedHoldDiagnostic(t, phase)
		})
	}
}

func checkBlockedHoldDiagnostic(t *testing.T, phase string) {
	t.Helper()
	r, clock := testHoldRuntime(t)
	w := &blockedHoldDiagnostic{match: phase, started: make(chan struct{}), release: make(chan struct{}), initial: make(chan struct{}, 1)}
	defer close(w.release)
	r.command = []string{"sh", "-c", "exit 7"}
	r.streams = HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: w}
	c, err := r.configuration()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r.listener, err = r.listen(t.Context(), r.socket)
	if err != nil {
		t.Fatal(err)
	}
	defer r.listener.Close()
	r.server = &holdServer{}
	go r.serve(ctx)
	ended := make(chan int, 1)
	go func() { code := r.hold(ctx, c, 7, w); _ = r.listener.Close(); ended <- code }()
	<-clock.timers // Initial, unoffered cap.
	if phase == "command exited" {
		<-w.started
	} else {
		<-w.initial
	}
	checkHeldCountdown(t, r.clientHoldWait(t, ctx, "offer"), 1200000, false)
	timer := <-clock.timers
	if phase == "fix command failed" {
		_, next := sendHold(t, filepath.Join(r.root, "hold.sock"), fixRequest(1, "blocked-diagnostic"))
		if f := finalHold(t, next); f.Type != "rerunning" {
			t.Fatal(f)
		}
	}
	if phase == "hold expired" {
		clock.advance(20 * time.Minute)
		timer <- clock.Now()
	}
	select {
	case <-w.started:
	case <-time.After(30 * time.Second):
		t.Fatal("diagnostic did not reach blocked sink")
	}
	if phase != "hold expired" {
		clock.advance(20 * time.Minute)
		// A fix request is a first pickup; it and the failed fix replace the start timer.
		for drained := false; !drained; {
			select {
			case timer = <-clock.timers:
			default:
				drained = true
			}
		}
		timer <- clock.Now()
	}
	assertExpiredHold(t, r, ended)
}

func assertExpiredHold(t *testing.T, r holdRuntime, ended <-chan int) {
	t.Helper()
	select {
	case code := <-ended:
		if code != 7 {
			t.Fatal("saved failure changed", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("diagnostic I/O extended the hold")
	}
	if _, err := os.Stat(filepath.Join(r.root, "hold.sock")); !os.IsNotExist(err) {
		t.Fatal("expired socket remains", err)
	}
}

func awaitHoldDiagnostic(t *testing.T, w *holdReadyWriter, message string) bool {
	t.Helper()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if strings.Contains(holdDiagnosticText(w), message) {
			return true
		}
		select {
		case <-timer.C:
			return false
		case <-ticker.C:
		}
	}
}
