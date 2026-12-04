package argojob

import (
	"net"
	"testing"
	"time"
)

func TestReviewI1987StatusAfterIdleExpiry(t *testing.T) {
	o, socket, _ := testHoldOwner(t)
	_, frame, _, _ := o.admit(t.Context(), fixRequest(1, "cycle"))
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	// Put the admitted operation beyond its idle deadline in real socket time.
	o.mu.Lock()
	o.deadline = o.runtime.now().Add(-time.Second)
	o.mu.Unlock()
	if o.expire() {
		t.Fatal("accepted rerun expired")
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(o.runtime.now().Add(time.Second))
	request := holdRequest{Version: holdProtocol, UID: "uid", Op: "status"}
	if err := writeHoldFrame(conn, request); err != nil {
		t.Fatal(err)
	}
	var result holdFrame
	if err := readHoldFrame(conn, &result); err != nil {
		t.Fatal(err)
	}
	if result.Type != "rerunning" {
		t.Fatalf("live accepted rerun became unobservable: %+v", result)
	}
}

func TestReviewI1987PausedTimerUsesCap(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	clock.advance(20*time.Minute - time.Millisecond)
	o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	first := o.expiryTimer()
	clock.advance(time.Millisecond)
	if o.expire() {
		t.Fatal("paused hold spent idle time")
	}
	next := o.expiryTimer()
	if got := clock.duration(next); got < time.Hour {
		t.Fatalf("paused timer repeats frozen idle remainder: first=%s next=%s; cap is %s away", clock.duration(first), got, o.since.Add(4*time.Hour).Sub(clock.Now()))
	}
}

func TestReviewI1987FailureAfterIdleExpiry(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	request := fixRequest(1, "cycle")
	_, frame, _, _ := o.admit(t.Context(), request)
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	clock.advance(20 * time.Minute)
	if o.expire() {
		t.Fatal("accepted rerun expired")
	}
	if !o.finishAuthored(t.Context(), holdCommandResult{request: request, code: 23}) || o.authoredExit() != 23 {
		t.Fatal("failed rerun reheld after expiry or lost exit status")
	}
}
