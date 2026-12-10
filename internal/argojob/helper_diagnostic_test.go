package argojob

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	timer := <-clock.timers
	if phase != "command exited" {
		<-w.initial
	}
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
	case <-time.After(time.Second):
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
	case <-time.After(time.Second):
		t.Fatal("diagnostic I/O extended the hold")
	}
	if _, err := os.Stat(filepath.Join(r.root, "hold.sock")); !os.IsNotExist(err) {
		t.Fatal("expired socket remains", err)
	}
}

func awaitHoldDiagnostic(t *testing.T, w *holdReadyWriter, message string) bool {
	t.Helper()
	timer := time.NewTimer(time.Second)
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
