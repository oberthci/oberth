package argojob

import (
	"net"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"k8s.io/utils/clock"
)

func TestFailedRerunReportsItsOwnHoldStart(t *testing.T) {
	r, logical := testHoldCommandRuntime(t)
	o, path := startTestHoldOwner(t, r)
	status := func() holdFrame {
		_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
		return finalHold(t, next)
	}
	first := status()
	if first.Type != "held" || first.Generation != 1 || !first.HeldSince.Equal(logical.Now()) {
		t.Fatal(first)
	}
	// Pause the idle window while the original four-hour cap continues to run.
	o.mu.Lock()
	o.waitLocked(true)
	o.unlock()
	logical.advance(admissioncontract.MaxHoldTTL - 5*time.Minute)
	before := status()
	request := holdRequest{Generation: 1, OperationID: "failed-rerun"}
	if o.finishAuthored(t.Context(), holdCommandResult{request: request, code: 8}) {
		t.Fatal("failed rerun did not reenter the hold")
	}
	second := status()
	if second.Type != "held" || second.Generation != 2 || !second.HeldSince.Equal(logical.Now()) {
		t.Fatal("second entry did not publish its own start", second)
	}
	if !second.OpenBy.Equal(first.HeldSince.Add(admissioncontract.MaxHoldTTL)) || second.RemainingMS != before.RemainingMS || second.ClockReason != before.ClockReason || second.TTL != first.TTL {
		t.Fatal("reentry changed the hold clock", first, before, second)
	}
}

func TestHoldSocketAfterFrozenFixture(t *testing.T) {
	_, path, logical := testHoldOwner(t)
	frozen := logical.Now()
	// Real socket deadlines need a real wait: deliberately age the fixture past
	// the framing budget. There is no upper wall-clock assertion under load.
	<-clock.RealClock{}.After(1100 * time.Millisecond)
	t.Logf("first request after %s with logical time frozen", (clock.RealClock{}).Now().Sub(frozen))
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if f := finalHold(t, next); f.Type != "held" || !f.HeldSince.Equal(frozen) || f.TTL != 1200 || f.RemainingMS != (20*time.Minute).Milliseconds() {
		t.Fatal("real I/O changed logical hold time", f)
	}
	if !logical.Now().Equal(frozen) {
		t.Fatal("request advanced logical time")
	}
	logical.advance(21 * time.Minute)
	_, next = sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if f := finalHold(t, next); f.Type != "closed" {
		t.Fatal("logical expiry no longer applies", f)
	}
}

func TestHoldUnavailableWithPastLogicalTime(t *testing.T) {
	r, logical := testHoldCommandRuntime(t)
	logical.advance(-time.Hour)
	owner, client := net.Pipe()
	defer client.Close()
	done := make(chan struct{})
	go func() { r.unavailable(owner); close(done) }()
	request := holdRequest{Version: holdProtocol, UID: "uid", Op: "status", Generation: 3, OperationID: "probe"}
	if err := writeHoldFrame(client, request); err != nil {
		t.Fatal(err)
	}
	var f holdFrame
	if err := readHoldFrame(client, &f); err != nil {
		t.Fatal(err)
	}
	<-done
	if f.Type != "closed" || f.Reason != "hold owner unavailable" || f.Remedy != "Abandon the hold." || f.Generation != request.Generation || f.OperationID != request.OperationID {
		t.Fatal("pre-hold reply changed", f)
	}
}
