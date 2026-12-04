package argojob

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHoldLogCappedByNativeDeadline(t *testing.T) {
	r, clock := testHoldRuntime(t)
	deadline := clock.Now().Add(time.Minute)
	env := r.env
	r.env = func(key string) string {
		if key == "ARGO_DEADLINE" {
			return deadline.Format(time.RFC3339Nano)
		}
		return env(key)
	}
	c, err := r.configuration()
	if err != nil {
		t.Fatal(err)
	}
	o := newHoldOwner(t.Context(), r, c, 7)
	got := holdFailureMessage(7, o.effectiveDeadline(t.Context()))
	if !strings.Contains(got, "until "+deadline.UTC().Format("15:04")+" UTC") {
		t.Fatal("log exceeds native deadline", got)
	}
}

func TestHoldStatusAnswersDuringInputScan(t *testing.T) {
	o, path, _ := testHoldOwner(t)
	gate := make(chan struct{})
	defer close(gate)
	o.mu.Lock()
	o.children[99999999] = &inspection{done: gate}
	stopped := o.stopped
	o.mu.Unlock()
	_, _ = sendHold(t, path, fixRequest(1, "scan"))
	<-stopped
	conn, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if err := conn.SetReadDeadline(o.runtime.now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if frame := next(); frame.Type != "held" || frame.Generation != 1 {
		t.Fatal("scan hid current hold", frame)
	}
	// Probe uses the same status request, and invalid identities still fail.
	probe, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	if err = writeHoldFrame(probe, holdRequest{Version: holdProtocol, UID: "other", Op: "status"}); err != nil {
		t.Fatal(err)
	}
	if err = probe.SetReadDeadline(o.runtime.now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var frame holdFrame
	if err = readHoldFrame(probe, &frame); err != nil || frame.Type != "refused" {
		t.Fatal(frame, err)
	}
}

func TestHoldInputScanTimeoutHasOwnReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, []byte("input"), 0600); err != nil {
		t.Fatal(err)
	}
	r := artifactRuntime(t, map[string]string{"input": path})
	c, err := r.configuration()
	if err != nil {
		t.Fatal(err)
	}
	o := newHoldOwner(t.Context(), r, c, 7)
	ctx, cancel := context.WithDeadline(t.Context(), r.now().Add(-time.Second))
	defer cancel()
	frame := o.checkInputs(ctx)
	if frame == nil || frame.Refusal != "hold_input_timeout" || frame.Reason != "input check timed out" {
		t.Fatal("scan timeout was reported as changed", frame)
	}
}

func TestHoldStatusAnswersDuringInputRecapture(t *testing.T) {
	r, _ := testHoldRuntime(t)
	o, path := startTestHoldOwner(t, r)
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	env := r.env
	o.mu.Lock()
	o.runtime.env = func(key string) string {
		if key == "OBERTH_HOLD_INPUTS" {
			close(entered)
			<-release
		}
		return env(key)
	}
	o.mu.Unlock()
	completed := make(chan bool, 1)
	go func() {
		completed <- o.finishAuthored(t.Context(), holdCommandResult{request: fixRequest(1, "failed"), code: 7})
	}()
	<-entered
	conn, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if err := conn.SetReadDeadline(r.now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	frame := next()
	if frame.Type != "held" || frame.Generation != 2 || len(frame.Results) != 1 {
		t.Fatal("recapture hid failed fix receipt", frame)
	}
}

func TestHoldRerunReportsOwnDuration(t *testing.T) {
	r, clock := testHoldRuntime(t)
	input, sender := io.Pipe()
	output, writer := io.Pipe()
	defer input.Close()
	defer sender.Close()
	defer output.Close()
	defer writer.Close()
	r.command = []string{"sh", "-c", "printf x; read answer; exit 7"}
	r.streams = HoldIO{In: input, Out: writer, Err: io.Discard}
	o, path := startTestHoldOwner(t, r)
	clock.advance(5 * time.Minute)
	_, frame, _, _ := o.admit(t.Context(), fixRequest(1, "failed"))
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	o.startAuthored(<-o.dispatch)
	if _, err := io.ReadFull(output, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	clock.advance(2 * time.Second)
	if _, err := io.WriteString(sender, "finish\n"); err != nil {
		t.Fatal(err)
	}
	if err := sender.Close(); err != nil {
		t.Fatal(err)
	}
	if o.finishAuthored(t.Context(), <-o.completed) {
		t.Fatal("failed rerun closed hold")
	}
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	frame = next()
	body, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	if err = json.Unmarshal(body, &status); err != nil {
		t.Fatal(err)
	}
	if status["command_duration_ms"] != float64(2000) {
		t.Fatal("duration includes idle hold time or was lost", status)
	}
}
