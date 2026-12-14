package argojob

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestTimeoutHoldBindsDeliveredSource(t *testing.T) {
	r, clock := portableTimeoutRuntime(t)
	source := filepath.Join(t.TempDir(), "source")
	outside := t.TempDir()
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{source, outside} {
		if err := os.WriteFile(filepath.Join(dir, "a"), []byte("broken\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r.sourceRoot = source
	r.rerunPeer = func(net.Conn) bool { return true }
	env := r.env
	r.env = func(k string) string {
		if k == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return env(k)
	}
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer write.Close()
	log := &timeoutHoldLog{lines: make(chan string, 16)}
	ended := make(chan int, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		ended <- r.run(ctx, []string{"sh", "-c", `mv "$1" "$1-delivered" && mv "$2" "$1"; echo swapped; read line`, "sh", source, outside}, HoldIO{In: input, Out: log, Err: log})
	}()
	timer := <-clock.timers
	log.await(t, "swapped")
	clock.advance(time.Minute)
	timer <- clock.Now()
	<-clock.timers
	log.await(t, "held for a fix")
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: assistpatch.File{Data: []byte("broken\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed\n")}}}}
	_, next := sendHold(t, r.socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "swap", Op: "apply", Submission: &c})
	if f := finalHold(t, next); f.Type != "refused" || f.Reason != "patch path outside source" {
		t.Fatal("changed delivered root accepted", f)
	}
	body, err := os.ReadFile(filepath.Join(source, "a"))
	if err != nil || string(body) != "broken\n" {
		t.Fatal("replacement source changed", string(body), err)
	}
	_, next = sendHold(t, r.socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, Op: "release"})
	if f := finalHold(t, next); f.Type != "closed" {
		t.Fatal(f)
	}
	if code := <-ended; code != 124 {
		t.Fatal(code)
	}
}

func TestTimeoutHoldRerunBecomesPatchOnly(t *testing.T) {
	o, result := timeoutHoldRerun(t, nil)
	if result.code != 124 || o.finishAuthored(t.Context(), result) {
		t.Fatal("rerun timeout lost hold", result)
	}
	_, status, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if status.Type != "held" || status.Reason != patchOnlyHoldReason {
		t.Fatal("failed rerun lost patch-only receipt", status)
	}
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 2, OperationID: "inspect", Op: "exec", Argv: []string{"true"}})
	if frame.Type != "refused" || frame.Reason != "patch-only hold: exec disabled" {
		t.Fatal("timed-out rerun remained inspectable", frame)
	}
}

func TestTimeoutHoldDeliveryMustStartUserCommand(t *testing.T) {
	for _, started := range []bool{false, true} {
		t.Run(map[bool]string{false: "delivery pending", true: "user command running"}[started], func(t *testing.T) {
			checkTimeoutHoldDelivery(t, started)
		})
	}
}

func checkTimeoutHoldDelivery(t *testing.T, started bool) {
	t.Helper()
	r, clock := portableTimeoutRuntime(t)
	binary := filepath.Join(t.TempDir(), "oberth")
	script := "#!/bin/sh\n"
	if started {
		script += "printf '\\001' >&3\n"
	}
	script += "echo delivery-reached\nread line\nexit 124\n"
	if err := testwait.WriteExecutable(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	defer write.Close()
	log := &timeoutHoldLog{lines: make(chan string, 16)}
	ended := make(chan int, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		ended <- r.run(ctx, []string{binary, "secretstore", "exec", "--", "unused"}, HoldIO{In: input, Out: log, Err: log})
	}()
	log.await(t, "delivery-reached")
	if !started {
		select {
		case <-clock.timers:
			t.Fatal("delivery armed the user execution timer")
		default:
		}
		clock.advance(time.Minute)
		if _, err := io.WriteString(write, "failed delivery\n"); err != nil {
			t.Fatal(err)
		}
	} else {
		timer := <-clock.timers
		clock.advance(time.Minute)
		timer <- clock.Now()
		<-clock.timers
		log.await(t, "held for a fix")
		_, next := sendHold(t, r.socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, Op: "release"})
		if f := finalHold(t, next); f.Type != "closed" {
			t.Fatal(f)
		}
	}
	select {
	case code := <-ended:
		if code != 124 {
			t.Fatal("timeout changed delivery status", code)
		}
	case <-clock.timers:
		t.Fatal("secret delivery timeout entered a hold")
	}
}

func TestTimeoutHoldRerunCleanupFailureEndsHelper(t *testing.T) {
	o, result := timeoutHoldRerun(t, func(context.Context) error { return errors.New("hold processes remain") })
	if result.cleanupErr == nil || !o.finishAuthored(t.Context(), result) || !o.closed || o.endReason != "timeout cleanup failed" {
		t.Fatal("failed timeout cleanup entered another hold", result, o.closed, o.endReason)
	}
}

func timeoutHoldRerun(t *testing.T, quiesce func(context.Context) error) (*holdOwner, holdCommandResult) {
	t.Helper()
	r, clock := portableTimeoutRuntime(t)
	r.commandTimeout = time.Minute
	r.quiesce = quiesce
	r.start = func([]string, string) (*inspection, error) { return nil, errors.New("unexpected exec") }
	input, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	t.Cleanup(func() { _ = write.Close() })
	r.command = []string{"sh", "-c", "read line"}
	r.streams = HoldIO{In: input, Out: io.Discard, Err: io.Discard}
	o := newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 3 * time.Minute, notice: 3 * time.Minute}, 7)
	t.Cleanup(o.close)
	request := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "resume", Op: "rerun"}
	o.rerun = &request
	o.startAuthored(t.Context(), request)
	timer := <-clock.timers
	clock.advance(time.Minute)
	timer <- clock.Now()
	result := <-o.completed
	return o, result
}
