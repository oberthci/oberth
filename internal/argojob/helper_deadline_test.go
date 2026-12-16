package argojob

import (
	"net"
	"testing"
	"time"

	"k8s.io/utils/clock"
)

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
