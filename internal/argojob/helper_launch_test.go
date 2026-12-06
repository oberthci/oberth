package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/testwait"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHoldOriginalLaunchFailureCanBeFixed(t *testing.T) {
	for _, kind := range []string{"missing", "permission", "interpreter"} {
		t.Run(kind, func(t *testing.T) {
			command := brokenLaunchCommand(t, kind)
			f := launchFailureLoop(t, command)
			first := loopGeneration(t, f, 1)
			if first.OriginalExit != 127 {
				t.Fatal("launch failure lost authored exit", first)
			}
			if reply := loopFrame(t, f, fixRequest(1, "still-missing")); reply.Type != "rerunning" {
				t.Fatal(reply)
			}
			second := loopGeneration(t, f, 2)
			if second.HeldSince != first.HeldSince || second.RemainingMS != first.RemainingMS || len(second.Results) != 1 || second.Results[0].ExitCode != 127 {
				t.Fatal("failed launch renewed hold or lost receipt", first, second)
			}
			repairLaunchCommand(t, command)
			if reply := loopFrame(t, f, fixRequest(2, "fixed")); reply.Type != "rerunning" {
				t.Fatal(reply)
			}
			assertFixedLaunchEnded(t, f)
		})
	}
}

func launchFailureLoop(t *testing.T, command string) *fixLoop {
	t.Helper()
	r, clock := testHoldRuntime(t)
	f := &fixLoop{runtime: r, clock: clock, socket: filepath.Join(r.root, "hold.sock"), done: make(chan struct{}), diagnostic: &holdReadyWriter{ready: make(chan struct{})}}
	ctx, cancel := context.WithCancel(t.Context())
	f.cancel = cancel
	go func() {
		f.code = r.run(ctx, []string{command}, HoldIO{Out: io.Discard, Err: f.diagnostic})
		close(f.done)
	}()
	t.Cleanup(func() { cancel(); <-f.done })
	wait, stopWait := testwait.Context(t)
	defer stopWait()
	started := time.Now() //nolint:forbidigo // Measure native launch readiness.
	select {
	case <-f.diagnostic.ready:
	case <-wait.Done():
		t.Fatalf("command launch failure did not hold after %s: %v; %s", time.Since(started), wait.Err(), holdDiagnosticText(f.diagnostic)) //nolint:forbidigo // Include elapsed fixture time.
	}
	return f
}

func TestHoldOriginalLaunchFailureAbandon(t *testing.T) {
	f := launchFailureLoop(t, filepath.Join(t.TempDir(), "missing"))
	if reply := loopFrame(t, f, holdRequest{Version: holdProtocol, Op: "release", UID: "uid", Generation: 1, OperationID: "abandon"}); reply.Type != "closed" {
		t.Fatal(reply)
	}
	<-f.done
	if f.code != 127 {
		t.Fatal("abandon changed launch failure exit", f.code)
	}
}

func brokenLaunchCommand(t *testing.T, kind string) string {
	t.Helper()
	command := filepath.Join(t.TempDir(), "tool")
	if kind == "missing" {
		return command
	}
	mode := os.FileMode(0600)
	if kind == "interpreter" {
		mode = 0700
	}
	if err := os.WriteFile(command, []byte("#!/missing-interpreter\n"), mode); err != nil {
		t.Fatal(err)
	}
	return command
}

func repairLaunchCommand(t *testing.T, command string) {
	t.Helper()
	if err := os.WriteFile(command, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(command, 0700); err != nil {
		t.Fatal(err)
	}
}

func assertFixedLaunchEnded(t *testing.T, f *fixLoop) {
	t.Helper()
	select {
	case <-f.done:
		if f.code != 0 {
			t.Fatal("fixed launch did not pass", f.code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fixed launch did not end")
	}
}

func TestHoldCanceledLaunchFailureDoesNotHold(t *testing.T) {
	r, _ := testHoldRuntime(t)
	signals := make(chan os.Signal, 1)
	signals <- syscall.SIGTERM
	r.signals = signals
	if code := r.run(t.Context(), []string{filepath.Join(t.TempDir(), "missing")}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 127 {
		t.Fatal("canceled launch changed its exit", code)
	}
}
