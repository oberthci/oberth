package argojob

import (
	"context"
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8s.io/utils/clock"
)

type fixLoop struct {
	cancel                   context.CancelFunc
	diagnostic               *holdReadyWriter
	runtime                  holdRuntime
	clock                    *holdTestClock
	edit, executions, socket string
	done                     chan struct{}
	code                     int
}

func fixLoopFixture(t *testing.T) *fixLoop {
	t.Helper()
	r, clock := testHoldRuntime(t)
	dir := t.TempDir()
	f := &fixLoop{runtime: r, clock: clock, edit: filepath.Join(dir, "fix"), executions: filepath.Join(dir, "commands"), socket: filepath.Join(r.root, "hold.sock"), done: make(chan struct{})}
	writeFix(t, f, 0)
	ctx, cancel := context.WithCancel(t.Context())
	f.cancel = cancel
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	f.diagnostic = diagnostic
	command := []string{"sh", "-c", `n=$(cat "$1"); printf '%s\n' "$n" >> "$2"; test "$n" = 3 && exit 0; exit 7`, "sh", f.edit, f.executions}
	go func() {
		f.code = r.run(ctx, command, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: diagnostic})
		close(f.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-f.done:
		case <-time.After(30 * time.Second):
			t.Error("held command did not stop")
		}
	})
	wait, stopWait := testwait.Context(t)
	defer stopWait()
	started := time.Now() //nolint:forbidigo // Measure fixture readiness under real CPU load.
	select {
	case <-diagnostic.ready:
	case <-wait.Done():
		t.Fatalf("initial command did not hold after %s: %v; %s", time.Since(started), wait.Err(), holdDiagnosticText(diagnostic)) //nolint:forbidigo // Include elapsed fixture time.
	}
	return f
}
func writeFix(t *testing.T, f *fixLoop, n int) {
	t.Helper()
	if err := os.WriteFile(f.edit, fmt.Appendf(nil, "%d", n), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixRequest(generation int64, id string) holdRequest {
	return holdRequest{Version: holdProtocol, Op: "rerun", UID: "uid", Generation: generation, OperationID: id}
}
func loopFrame(t *testing.T, f *fixLoop, q holdRequest) holdFrame {
	t.Helper()
	conn, next := sendHold(t, f.socket, q)
	if err := conn.SetDeadline((clock.RealClock{}).Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	frame := next()
	_ = conn.Close()
	return frame
}
func loopGeneration(t *testing.T, f *fixLoop, generation int64) holdFrame {
	t.Helper()
	timeout := time.After(30 * time.Second)
	for {
		frame := loopFrame(t, f, holdRequest{Version: holdProtocol, Op: "status", UID: "uid"})
		if frame.Type == "held" && frame.Generation == generation {
			return frame
		}
		select {
		case <-timeout:
			t.Fatal("next generation did not hold", frame)
		default:
		}
	}
}
func loopCommands(t *testing.T, f *fixLoop) string {
	t.Helper()
	body, err := os.ReadFile(f.executions)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
func TestSameRunThreeFixes(t *testing.T) {
	f := fixLoopFixture(t)
	for generation := int64(1); generation <= 3; generation++ {
		frame := loopGeneration(t, f, generation)
		if frame.OriginalExit != 7 {
			t.Fatal("failure was lost", frame)
		}
		writeFix(t, f, int(generation))
		reply := loopFrame(t, f, fixRequest(generation, fmt.Sprintf("cycle-%d", generation)))
		if reply.Type != "rerunning" || reply.Generation != generation {
			t.Fatal("fix refused", reply)
		}
	}
	select {
	case <-f.done:
		if f.code != 0 {
			t.Fatal("third fix failed", f.code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("third fix did not finish")
	}
	if got := loopCommands(t, f); got != "0\n1\n2\n3\n" {
		t.Fatal("authored command changed or a fix repeated", got)
	}
}
func TestFailedFixStaysHeld(t *testing.T) {
	f := fixLoopFixture(t)
	writeFix(t, f, 1)
	if reply := loopFrame(t, f, fixRequest(1, "cycle-1")); reply.Type != "rerunning" {
		t.Fatal(reply)
	}
	frame := loopGeneration(t, f, 2)
	if frame.Reason != "fix command failed" || len(frame.Results) != 1 || frame.Results[0].Generation != 1 || frame.Results[0].Outcome != "failed" || frame.Results[0].ExitCode != 7 {
		t.Fatal("failed fix receipt was lost", frame)
	}
	select {
	case <-f.done:
		t.Fatal("failed fix ended the hold")
	default:
	}
	f.cancel()
	<-f.done
	if !awaitHoldDiagnostic(t, f.diagnostic, "fix command failed") {
		t.Fatal("failed fix message was lost")
	}

}
func TestAssistResumeDispatchOnce(t *testing.T) {
	f := fixLoopFixture(t)
	writeFix(t, f, 1)
	q := fixRequest(1, "cycle-1")
	if reply := loopFrame(t, f, q); reply.Type != "rerunning" {
		t.Fatal(reply)
	}
	loopGeneration(t, f, 2)
	for range 3 {
		if reply := loopFrame(t, f, q); reply.Type != "result" || reply.Generation != 1 || reply.OperationID != q.OperationID {
			t.Fatal("recorded operation was not returned", reply)
		}
	}
	loopGeneration(t, f, 2)
	if got := loopCommands(t, f); got != "0\n1\n" {
		t.Fatal("repeated operation re-executed", got)
	}
}
func TestSameRunTwoHeldSteps(t *testing.T) {
	first, second := fixLoopFixture(t), fixLoopFixture(t)
	writeFix(t, second, 1)
	loopFrame(t, second, fixRequest(1, "second-1"))
	loopGeneration(t, second, 2)
	if frame := loopGeneration(t, first, 1); frame.OriginalExit != 7 || loopCommands(t, first) != "0\n" {
		t.Fatal("sibling fix released another hold")
	}
	writeFix(t, first, 1)
	loopFrame(t, first, fixRequest(1, "first-1"))
	loopGeneration(t, first, 2)
}
func TestAssistHoldDeadlineUnchanged(t *testing.T) {
	f := fixLoopFixture(t)
	<-f.clock.timers // Initial, unoffered cap.
	first := loopFrame(t, f, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "readiness", Op: "offer"})
	checkHeldCountdown(t, first, 1200000, false)
	<-f.clock.timers // Consume the notice timer before pickup replaces it.
	loopFrame(t, f, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "pickup", Op: "pickup"})
	// Fire the replacement timer that governs the picked-up hold.
	var timer chan time.Time
	select {
	case timer = <-f.clock.timers:
	case <-time.After(30 * time.Second):
		t.Fatal("pickup did not restart the expiry timer")
	}
	f.clock.advance(5 * time.Minute)
	writeFix(t, f, 1)
	loopFrame(t, f, fixRequest(1, "cycle-1"))
	next := loopGeneration(t, f, 2)
	if !next.HeldSince.Equal(f.clock.Now()) {
		t.Fatal("rerun kept the previous hold start", first, next)
	}
	if next.TTL != first.TTL || next.RemainingMS != first.RemainingMS-(5*time.Minute).Milliseconds() {
		t.Fatal("rerun renewed the deadline", first, next)
	}
	f.clock.advance(15 * time.Minute)
	timer <- f.clock.Now()
	select {
	case <-f.done:
		if f.code != 7 {
			t.Fatal(f.code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("original expiry did not end the hold")
	}
	if !awaitHoldDiagnostic(t, f.diagnostic, "hold expired") {
		t.Fatal("expiry message was lost")
	}

}
func TestAssistRestartMidHold(t *testing.T) {
	f := fixLoopFixture(t)
	before := loopGeneration(t, f, 1)
	reconnected := f.runtime
	if code := reconnected.client(t.Context(), []string{"status", "--pod-uid", "uid"}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 0 {
		t.Fatal(code)
	}
	if got := loopCommands(t, f); got != "0\n" {
		t.Fatal("reconnection dispatched", got)
	}
	if code := reconnected.run(t.Context(), []string{"sh", "-c", "exit 0"}, HoldIO{Out: io.Discard, Err: io.Discard}); code != 70 {
		t.Fatal("wrapper restarted authored command", code)
	}
	after := loopGeneration(t, f, 1)
	if after.HeldSince != before.HeldSince || after.RemainingMS != before.RemainingMS {
		t.Fatal("restart changed hold lifetime")
	}
}
func TestAssistRestartUnknownDispatch(t *testing.T) {
	f := fixLoopFixture(t)
	writeFix(t, f, 1)
	conn, _ := sendHold(t, f.socket, fixRequest(1, "cycle-1"))
	_ = conn.Close()
	loopGeneration(t, f, 2)
	q := fixRequest(1, "cycle-1")
	q.Op = "status"
	if result := loopFrame(t, f, q); result.Type != "result" || result.Code != 7 {
		t.Fatal("unknown dispatch was not reconciled", result)
	}
	if got := loopCommands(t, f); got != "0\n1\n" {
		t.Fatal("recovery replayed", got)
	}
}
func TestAssistAbandonNoRerun(t *testing.T) {
	f := fixLoopFixture(t)
	writeFix(t, f, 3)
	frame := loopFrame(t, f, holdRequest{Version: holdProtocol, Op: "release", UID: "uid", Generation: 1, OperationID: "abandon"})
	if frame.Type != "closed" {
		t.Fatal(frame)
	}
	select {
	case <-f.done:
		if f.code != 7 {
			t.Fatal("abandon lost failure", f.code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("abandon did not end hold")
	}
	if got := loopCommands(t, f); got != "0\n" {
		t.Fatal("abandon ran the command", got)
	}
}
func TestAssistPeerCheck(t *testing.T) {
	owner, path, _ := testHoldOwner(t)
	owner.runtime.rerunPeer = func(_ net.Conn) bool { return false }
	_, next := sendHold(t, path, fixRequest(1, "cycle-1"))
	if f := next(); f.Type != "refused" || f.Reason != "rerun requires server exec" {
		t.Fatal("inspection reached resume", f)
	}
}

func TestAssistProtocol3(t *testing.T) {
	if holdProtocol != 3 {
		t.Fatal("helper protocol is not 3")
	}
	r, _ := testHoldRuntime(t)
	previous := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_PROTOCOL" {
			return "2"
		}
		return previous(key)
	}
	if _, err := r.configuration(); err == nil {
		t.Fatal("old protocol was accepted")
	}
}
func TestAssistResumeStopsInspections(t *testing.T) {
	o, _, _ := testHoldOwner(t)
	child, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "inspect", Op: "exec", Argv: []string{"sh", "-c", "exec cat /dev/zero >/dev/null"}})
	if child == nil {
		t.Fatal(frame)
	}
	cleanupInspection(t, child)
	defer child.out.Close()
	defer child.detail.Close()
	_, frame, _, _ = o.admit(t.Context(), fixRequest(1, "cycle-1"))
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	select {
	case <-child.done:
		if commandStatus(child.err) == 0 {
			t.Fatal("inspection survived rerun")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("inspection was not stopped")
	}
}

func TestAssistAuthoredContextPreserved(t *testing.T) {
	t.Setenv("OBERTH_FR3_CONTEXT", "original")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	r, _ := testHoldRuntime(t)
	fixed := filepath.Join(t.TempDir(), "fixed")
	output, diagnostic := &holdReadyWriter{ready: make(chan struct{})}, &holdReadyWriter{ready: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan int, 1)
	argv := []string{"sh", "-c", `printf '%s|%s|%s\n' "$PWD" "$OBERTH_FR3_CONTEXT" "$2"; printf 'authored:%s\n' "$2" >&2; test -f "$1"`, "sh", fixed, "value with spaces"}
	go func() { done <- r.run(ctx, argv, HoldIO{In: strings.NewReader(""), Out: output, Err: diagnostic}) }()
	wait, stopWait := testwait.Context(t)
	defer stopWait()
	started := time.Now() //nolint:forbidigo // Measure fixture readiness under real CPU load.
	select {
	case <-diagnostic.ready:
	case <-wait.Done():
		t.Fatalf("authored command did not hold after %s: %v; %s", time.Since(started), wait.Err(), holdDiagnosticText(diagnostic)) //nolint:forbidigo // Include elapsed fixture time.
	}
	if err = os.WriteFile(fixed, []byte("fix"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBERTH_FR3_CONTEXT", "changed")
	t.Chdir(t.TempDir())
	conn, next := sendHold(t, filepath.Join(r.root, "hold.sock"), fixRequest(1, "cycle-1"))
	_ = conn
	if f := next(); f.Type != "rerunning" {
		t.Fatal(f)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatal(code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("fix did not finish")
	}
	output.mu.Lock()
	body := output.body.String()
	output.mu.Unlock()
	expected := cwd + "|original|value with spaces\n"
	if body != expected+expected {
		t.Fatal("rerun changed argv, cwd, environment or stdout", body)
	}
	diagnostic.mu.Lock()
	detail := diagnostic.body.String()
	diagnostic.mu.Unlock()
	if strings.Count(detail, "authored:value with spaces") != 2 {
		t.Fatal("rerun lost the authored stderr stream", detail)
	}
}

func holdDiagnosticText(w *holdReadyWriter) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.String()
}
