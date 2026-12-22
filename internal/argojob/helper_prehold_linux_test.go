package argojob

import (
	"bytes"
	"context"
	"errors"
	"github.com/oberthci/oberth/internal/testwait"
	"io"
	"net"
	"reflect"
	"testing"
	"time"

	"k8s.io/utils/clock"
)

// Exercise run's real bindHoldSocket and accept loop while the authored command
// is blocked on stdin, then let that same command fail into a real hold.
func preHoldSocket(t *testing.T) (holdRuntime, string, func()) {
	t.Helper()
	cmd, uid, _ := holdSocketProcess(t, "owner", "printf ready; read finish; exit 7")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	ready := &holdReadyWriter{ready: make(chan struct{})}
	cmd.Stderr = ready
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Process.Kill(); <-done })
	started := make(chan error, 1)
	go func() { _, err := io.ReadFull(out, make([]byte, len("ready"))); started <- err }()
	wait, stopWait := testwait.Context(t)
	defer stopWait()
	began := time.Now() //nolint:forbidigo // Measure native command startup.
	select {
	case err := <-started:
		if err != nil {
			t.Fatal("authored command did not start", err, holdDiagnosticText(ready))
		}
	case <-wait.Done():
		t.Fatalf("authored command did not start after %s: %v; %s", time.Since(began), wait.Err(), holdDiagnosticText(ready)) //nolint:forbidigo // Include elapsed fixture time.
	}
	r := holdRuntime{env: func(string) string { return uid }, now: clock.RealClock{}.Now}
	return r, uid, func() {
		t.Helper()
		if _, err := io.WriteString(in, "finish\n"); err != nil {
			t.Fatal(err)
		}
		wait, stopWait := testwait.Context(t)
		defer stopWait()
		began := time.Now() //nolint:forbidigo // Measure entry into the native hold.
		select {
		case <-ready.ready:
		case <-wait.Done():
			t.Fatalf("command failure did not start a hold after %s: %v; %s", time.Since(began), wait.Err(), holdDiagnosticText(ready)) //nolint:forbidigo // Include elapsed fixture time.
		}
	}
}

func TestHoldRealClientBeforeHold(t *testing.T) {
	r, uid, hold := preHoldSocket(t)
	requests := [][]string{
		{"status", "--pod-uid", uid}, {"status", "--probe"},
		{"exec", "--pod-uid", uid, "--generation", "1", "--operation-id", "inspect", "--", "false"},
		{"release", "--pod-uid", uid, "--generation", "1"},
	}
	for _, op := range []string{"offer", "pause", "unpause", "rerun", "capture", "capture-result", "unseal", "rehydrate", "preview"} {
		requests = append(requests, []string{op, "--pod-uid", uid, "--generation", "1", "--operation-id", "fix"})
	}
	for _, args := range requests {
		t.Run(args[0]+"/"+args[1], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			var diagnostic bytes.Buffer
			started := r.now()
			code := r.client(ctx, args, HoldIO{Out: io.Discard, Err: &diagnostic})
			if code != 122 || r.now().Sub(started) >= time.Second || ctx.Err() != nil {
				t.Fatal("pre-hold client blocked or lost closed status", code, diagnostic.String(), ctx.Err())
			}
			checkPreHoldReply(t, args, diagnostic.Bytes())
		})
	}
	hold()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var diagnostic bytes.Buffer
	code := r.client(ctx, []string{"status", "--pod-uid", uid}, HoldIO{Out: io.Discard, Err: &diagnostic})
	frame, _, ok := holdReply(diagnostic.Bytes())
	if code != 0 || !ok || frame.Type != "held" || frame.Generation != 1 {
		t.Fatal("pre-hold requests interfered with later hold", code, diagnostic.String())
	}
}

func checkPreHoldReply(t *testing.T, args []string, diagnostic []byte) {
	t.Helper()
	if args[1] == "--probe" {
		if len(diagnostic) != 0 {
			t.Fatal("probe emitted a reply", string(diagnostic))
		}
		return
	}
	frame, _, ok := holdReply(diagnostic)
	request, _, err := (holdRuntime{}).clientRequest(args)
	if err != nil || !ok || !reflect.DeepEqual(frame, holdUnavailableFrame(request)) {
		t.Fatal("pre-hold reply differs from missing socket", string(diagnostic), err)
	}
}

func TestHoldFiftyPreHoldProbesDrainConnections(t *testing.T) {
	r, uid, _ := preHoldSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for range 50 {
		if code := r.client(ctx, []string{"status", "--probe"}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 122 {
			t.Fatal("pre-hold probes queued", code, ctx.Err())
		}
	}
	// Retain the sockets on the client side and require the server to close
	// every one. Reading the reply alone could hide leaked open connections.
	for range 50 {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", r.socketName(uid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		deadline, _ := ctx.Deadline()
		_ = conn.SetDeadline(deadline)
		request := holdRequest{Version: holdProtocol, UID: uid, Op: "status"}
		if err := writeHoldFrame(conn, request); err != nil {
			t.Fatal(err)
		}
		var frame holdFrame
		if err := readHoldFrame(conn, &frame); err != nil || frame.Type != "closed" {
			t.Fatal("probe connection remained queued", frame, err)
		}
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatal("pre-hold connection was not closed promptly", err)
		}
	}
}
