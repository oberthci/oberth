package argojob

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (r holdRuntime) clientHoldWait(t *testing.T, ctx context.Context, ms int64) holdFrame {
	t.Helper()
	var out strings.Builder
	args := []string{"wait", "--pod-uid", "uid", "--generation", "1", "--operation-id", "siblings", "--timeout-ms", strconv.FormatInt(ms, 10)}
	if code := r.dispatch(ctx, args, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: &out}); code != 0 {
		t.Fatal("clock update refused", code, out.String())
	}
	frame, _, ok := holdReply([]byte(out.String()))
	if !ok || frame.Type != "held" || frame.OperationID != "siblings" {
		t.Fatal("clock update lost identity", out.String())
	}
	return frame
}

func TestDefaultHoldWaitFreezesCountdown(t *testing.T) {
	r, clock := testHoldRuntime(t)
	env := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_TTL" {
			return "180"
		}
		return env(key)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	ended := make(chan int, 1)
	go func() {
		ended <- r.dispatch(ctx, []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: diagnostic})
	}()
	timer := <-clock.timers
	<-diagnostic.ready
	clock.advance(20 * time.Second)
	wait := func(ms int64) holdFrame { return r.clientHoldWait(t, ctx, ms) }
	for i := 0; i < 61; i++ {
		if frame := wait(5000); !frame.TTLPaused || frame.RemainingMS != 160000 {
			t.Fatal("sibling wait consumed the default TTL", frame)
		}
		if i < 60 {
			clock.advance(4 * time.Second)
		}
	}
	// Firing the original TTL timer must recheck the extended deadline.
	timer <- clock.Now()
	timer = <-clock.timers
	if clock.duration(timer) != 165*time.Second {
		t.Fatal("old expiry timer ended a paused hold", clock.duration(timer))
	}
	if frame := wait(0); frame.TTLPaused || frame.RemainingMS != 160000 {
		t.Fatal("sibling completion did not restore the remaining budget", frame)
	}
	timer = <-clock.timers
	if clock.duration(timer) != 160*time.Second {
		t.Fatal("unpause did not reset the expiry timer", clock.duration(timer))
	}
	clock.advance(159 * time.Second)
	_, next := sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if frame := finalHold(t, next); frame.RemainingMS != 1000 || frame.Type != "held" {
		t.Fatal("unpause changed the remaining lifetime", frame)
	}
	clock.advance(time.Second)
	timer <- clock.Now()
	assertExpiredHold(t, r, ended)
}

func TestHoldWaitLeaseLapsesAndCannotRevive(t *testing.T) {
	o, path, clock := testHoldOwner(t)
	request := holdRequest{Version: holdProtocol, UID: "uid", Op: "wait", Generation: 1, OperationID: "siblings", TimeoutMS: 5000}
	_, next := sendHold(t, path, request)
	if f := finalHold(t, next); !f.TTLPaused || f.RemainingMS != 1200000 {
		t.Fatal(f)
	}
	clock.advance(6 * time.Second)
	_, next = sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	if f := finalHold(t, next); f.TTLPaused || f.RemainingMS != 1199000 {
		t.Fatal("lost observer left the countdown paused", f)
	}
	clock.advance(1199 * time.Second)
	_, next = sendHold(t, path, request)
	if f := finalHold(t, next); f.Type != "closed" || f.RemainingMS != 0 {
		t.Fatal("wait revived an expired hold", f)
	}
	if o.timeLeft() != 0 {
		t.Fatal("expired hold acquired more lifetime")
	}
}

func TestHoldWaitRequiresServerAndCurrentAttempt(t *testing.T) {
	for _, change := range []string{"peer", "UID", "generation", "limit"} {
		t.Run(change, func(t *testing.T) {
			r, _ := testHoldRuntime(t)
			r.rerunPeer = func(net.Conn) bool { return change != "peer" }
			o, path := startTestHoldOwner(t, r)
			original := o.deadline
			q := holdRequest{Version: holdProtocol, UID: "uid", Op: "wait", Generation: 1, OperationID: "siblings", TimeoutMS: 5000}
			switch change {
			case "UID":
				q.UID = "replacement"
			case "generation":
				q.Generation++
			case "limit":
				q.TimeoutMS++
			}
			_, next := sendHold(t, path, q)
			if f := finalHold(t, next); f.Type != "refused" {
				t.Fatal("unauthorized clock update accepted", f)
			}
			o.mu.Lock()
			unchanged := o.deadline.Equal(original) && o.pauseUntil.IsZero()
			o.mu.Unlock()
			if !unchanged {
				t.Fatal("refused clock update changed lifetime")
			}
		})
	}
}

func TestExplicitRerunEndsSiblingPause(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	original := o.deadline
	_, frame, _, _ := o.admit(holdRequest{Version: holdProtocol, UID: "uid", Op: "wait", Generation: 1, OperationID: "siblings", TimeoutMS: 5000})
	if !frame.TTLPaused {
		t.Fatal("hold did not pause", frame)
	}
	clock.advance(2 * time.Second)
	_, frame, _, _ = o.admit(fixRequest(1, "cycle-1"))
	if frame.Type != "rerunning" || !o.deadline.Equal(original.Add(2*time.Second)) || clock.Now().Before(o.pauseUntil) {
		t.Fatal("explicit rerun retained a future pause", frame, o.deadline, o.pauseUntil)
	}
}
