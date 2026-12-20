package argojob

import (
	"net"
	"syscall"
	"testing"
	"time"

	realclock "k8s.io/utils/clock"
)

// A connected silent inspection must still be canceled if its client
// disconnects after the request-framing timeout, before its execution budget.
func TestReviewI1987R2DisconnectAfterFramingTimeout(t *testing.T) {
	r, clock := testHoldRuntime(t)
	r.now = (realclock.RealClock{}).Now
	started := make(chan *inspection, 1)
	r.start = func(argv []string, input string) (*inspection, error) {
		child, err := startInspection(argv, input)
		if err == nil {
			started <- child
		}
		return child, err
	}
	_, socket := startTestHoldOwner(t, r)
	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	request := holdRequest{Version: holdProtocol, UID: "uid", Op: "exec", Generation: 1, OperationID: "late-disconnect", TimeoutMS: 60000, Argv: []string{"sh", "-c", "kill -STOP $$"}}
	if err := writeHoldFrame(conn, request); err != nil {
		t.Fatal(err)
	}
	child := <-started
	cleanupInspection(t, child)
	<-clock.timers // Keep execution budget unexpired.
	// Drain any keepalive, as a normally connected client would.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for {
			var frame holdFrame
			if readHoldFrame(conn, &frame) != nil {
				return
			}
		}
	}()
	<-time.After(1500 * time.Millisecond)
	select {
	case <-child.done:
		t.Fatal("connected inspection ended before its execution budget")
	default:
	}
	_ = conn.Close()
	<-drained
	select {
	case <-child.done:
		if commandStatus(child.err) != 128+int(syscall.SIGKILL) {
			t.Fatal(child.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("silent inspection survived disconnect after one-second framing timeout; execution budget remains unexpired")
	}
}
