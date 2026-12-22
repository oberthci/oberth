package argojob

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (r holdRuntime) clientHoldWait(t *testing.T, ctx context.Context, op string) holdFrame {
	t.Helper()
	var out strings.Builder
	args := []string{op, "--pod-uid", "uid", "--generation", "1", "--operation-id", "siblings"}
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
	<-clock.timers // Before the server offers, only the hard cap runs.
	<-diagnostic.ready
	checkHeldCountdown(t, r.clientHoldWait(t, ctx, "offer"), 180000, false)
	timer := <-clock.timers
	clock.advance(20 * time.Second)
	checkHeldCountdown(t, r.clientHoldWait(t, ctx, "pause"), 160000, true)
	bounded := <-clock.timers
	if clock.duration(bounded) != 4*time.Hour-20*time.Second {
		t.Fatal("pause did not install its bounded expiry", clock.duration(bounded))
	}
	// No observer renewal while serial work exceeds the entire default TTL.
	clock.advance(10 * time.Minute)
	_, next := sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	checkHeldCountdown(t, finalHold(t, next), 160000, true)
	// The original expiry notification must recheck the helper-owned pause.
	timer <- clock.Now()
	checkHeldCountdown(t, r.clientHoldWait(t, ctx, "unpause"), 160000, false)
	timer = <-clock.timers
	// Paused cap timers can precede the unpause notification.
	for clock.duration(timer) > 160*time.Second {
		timer = <-clock.timers
	}
	if clock.duration(timer) != 160*time.Second {
		t.Fatal("unpause did not reset the expiry timer", clock.duration(timer))
	}
	clock.advance(159 * time.Second)
	_, next = sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	checkHeldCountdown(t, finalHold(t, next), 1000, false)
	clock.advance(time.Second)
	timer <- clock.Now()
	// An old timer and the unpause can both request a replacement timer.
	select {
	case another := <-clock.timers:
		another <- clock.Now()
	default:
	}
	assertExpiredHold(t, r, ended)
}

func checkHeldCountdown(t *testing.T, frame holdFrame, remaining int64, paused bool) {
	t.Helper()
	if frame.Type != "held" || frame.RemainingMS != remaining || frame.TTLPaused != paused {
		t.Fatal("hold countdown changed", frame)
	}
}

func TestHoldPauseCannotReviveExpiredOwner(t *testing.T) {
	o, path, clock := testHoldOwner(t)
	clock.advance(20 * time.Minute)
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	if f := finalHold(t, next); f.Type != "closed" || f.RemainingMS != 0 {
		t.Fatal("pause revived an expired hold", f)
	}
	if o.timeLeft() != 0 || !o.pausedAt.IsZero() {
		t.Fatal("expired hold acquired more lifetime")
	}
}

func TestHoldWaitRequiresServerAndCurrentAttempt(t *testing.T) {
	for _, op := range []string{"offer", "pause", "unpause", "pickup"} {
		t.Run(op, func(t *testing.T) {
			for _, change := range []string{"peer", "UID", "generation", "closed"} {
				t.Run(change, func(t *testing.T) { checkHoldClockFence(t, op, change) })
			}
		})
	}
}

func checkHoldClockFence(t *testing.T, op, change string) {
	t.Helper()
	r, _ := testHoldRuntime(t)
	r.rerunPeer = func(net.Conn) bool { return change != "peer" }
	o, path := startTestHoldOwner(t, r)
	q := holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"}
	if op == "unpause" {
		o.admit(t.Context(), q)
	}
	original, pausedAt := o.deadline, o.pausedAt
	q.Op = op
	switch change {
	case "UID":
		q.UID = "replacement"
	case "generation":
		q.Generation++
	case "closed":
		o.close()
	}
	_, next := sendHold(t, path, q)
	if f := finalHold(t, next); f.Type != "refused" && (change != "closed" || f.Type != "closed") {
		t.Fatal("unauthorized clock update accepted", f)
	}
	o.mu.Lock()
	unchanged := o.deadline.Equal(original) && o.pausedAt.Equal(pausedAt)
	o.mu.Unlock()
	if !unchanged {
		t.Fatal("refused clock update changed lifetime")
	}
}

func TestPausedHoldIgnoresOldExpiry(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	if !frame.TTLPaused {
		t.Fatal(frame)
	}
	clock.advance(30 * time.Minute)
	if o.expire() || o.expiryTimer() == nil || o.timeLeft() != 20*time.Minute {
		t.Fatal("original expiry spent paused time or lost the cap timer")
	}
	_, frame, _, _ = o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "unpause", Generation: 1, OperationID: "siblings"})
	if frame.TTLPaused || frame.RemainingMS != 1200000 {
		t.Fatal("unpause changed the remaining lifetime", frame)
	}
	clock.advance(20 * time.Minute)
	if !o.expire() {
		t.Fatal("unpaused hold did not expire after its remaining lifetime")
	}
}

func TestPausedHoldAllowsBoundedInspection(t *testing.T) {
	o, path, clock := testHoldOwner(t)
	_, next := sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	if f := finalHold(t, next); !f.TTLPaused {
		t.Fatal(f)
	}
	clock.advance(30 * time.Minute)
	_, next = sendHold(t, path, holdRequest{Version: holdProtocol, UID: "uid", Op: "exec", Generation: 1, OperationID: "inspect", TimeoutMS: 1000, Argv: []string{"sh", "-c", "printf inspected"}})
	if frame := finalHold(t, next); frame.Type != "exit" || frame.Code != 0 {
		t.Fatal("paused hold refused inspection after its original deadline", frame)
	}
	if timer := <-clock.timers; clock.duration(timer) != time.Second || o.timeLeft() != 20*time.Minute {
		t.Fatal("paused inspection lost its request bound or spent hold time", clock.duration(timer), o.timeLeft())
	}
}

func TestPausedHoldPatchUsesRemainingBudget(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	o.mu.Lock()
	// An already-paused source hold whose original deadline is in the past.
	o.pausedAt = o.runtime.now().Add(-30 * time.Minute)
	o.deadline = o.pausedAt.Add(20 * time.Minute)
	o.mu.Unlock()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("source fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("paused hold used its elapsed original deadline for patch capture", err)
	}
}

func TestPausedHoldHonorsCancellation(t *testing.T) {
	r, clock := testHoldRuntime(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	ended := make(chan int, 1)
	go func() {
		ended <- r.dispatch(ctx, []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: diagnostic})
	}()
	<-diagnostic.ready
	if f := r.clientHoldWait(t, ctx, "pause"); !f.TTLPaused {
		t.Fatal(f)
	}
	clock.advance(30 * time.Minute)
	cancel()
	select {
	case code := <-ended:
		if code != 7 {
			t.Fatal("cancellation lost the held failure", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("paused helper ignored cancellation")
	}
}

func TestExplicitRerunEndsSiblingPause(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	original := o.deadline
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	if !frame.TTLPaused {
		t.Fatal("hold did not pause", frame)
	}
	clock.advance(2 * time.Second)
	_, frame, _, _ = o.admit(t.Context(), fixRequest(1, "cycle-1"))
	if frame.Type != "rerunning" || !o.deadline.Equal(original.Add(2*time.Second)) || !o.pausedAt.IsZero() {
		t.Fatal("explicit rerun retained a future pause", frame, o.deadline, o.pausedAt)
	}
}

// A lost observer must not retain a helper (and its run slot) indefinitely.
func TestHoldPauseExpiresWithoutObserver(t *testing.T) {
	r, clock := testHoldRuntime(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	ended := make(chan int, 1)
	go func() {
		ended <- r.dispatch(ctx, []string{"run", "--", "sh", "-c", "exit 7"}, HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: diagnostic})
	}()
	<-clock.timers
	<-diagnostic.ready
	checkHeldCountdown(t, r.clientHoldWait(t, ctx, "offer"), 1200000, false)
	<-clock.timers // Consume the notice timer before pausing it.
	checkHeldCountdown(t, r.clientHoldWait(t, ctx, "pause"), 1200000, true)
	var timer chan time.Time
	select {
	case timer = <-clock.timers:
	case <-time.After(5 * time.Second):
		t.Fatal("paused hold has no expiry timer")
	}
	if clock.duration(timer) != 4*time.Hour {
		t.Fatal("paused hold lacks a bounded expiry timer", clock.duration(timer))
	}
	clock.advance(365 * 24 * time.Hour)
	timer <- clock.Now()
	assertExpiredHold(t, r, ended)
}

func TestHoldPauseBudgetCannotBeRenewed(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	q := holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"}
	o.admit(t.Context(), q)
	clock.advance(3 * time.Hour)
	o.admit(t.Context(), q) // A repeated pause cannot reset the cap.
	q.Op = "unpause"
	o.admit(t.Context(), q)
	q.Op = "pause"
	o.admit(t.Context(), q)
	clock.advance(time.Hour - time.Second)
	_, frame, _, _ := o.admit(t.Context(), q)
	checkHeldCountdown(t, frame, 1000, true)
	q.Op = "unpause"
	o.admit(t.Context(), q)
	q.Op = "pause"
	_, frame, _, _ = o.admit(t.Context(), q)
	checkHeldCountdown(t, frame, 1000, true)
	clock.advance(time.Second)
	if !o.expire() {
		t.Fatal("repeated clock transitions renewed the pause cap")
	}
}

func TestClosedHoldDoesNotRearmExpiry(t *testing.T) {
	o, _, clock := testHoldOwner(t)
	clock.advance(20 * time.Minute)
	_, frame, _, release := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "release", Generation: 1})
	if frame.Type != "closed" || !release {
		t.Fatal("hold did not enter release", frame)
	}
	select {
	case <-o.done:
		t.Fatal("release already completed; missing the close/done window")
	default:
	}
	if o.expire() {
		t.Fatal("released hold changed to expired")
	}
	if timer := o.expiryTimer(); timer != nil {
		t.Fatal("released hold rearmed an elapsed timer")
	}
	if timer := o.resumeExpiryTimer(nil); timer != nil {
		t.Fatal("completion rearmed a released hold")
	}
	select {
	case <-clock.timers:
		t.Fatal("released hold allocated an expiry timer")
	default:
	}
}

func TestInspectionExitReportsHoldClock(t *testing.T) {
	r, clock := testHoldCommandRuntime(t)
	env := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_NOTICE_TTL" {
			return "120"
		}
		return env(key)
	}
	o, path := startTestHoldOwner(t, r)
	if o.timeLeft() != 2*time.Minute {
		t.Fatal("fixture did not start in the notice window", o.timeLeft())
	}
	_, frames := sendHold(t, path, holdRequest{
		Version: holdProtocol, UID: "uid", Op: "exec", Generation: 1, OperationID: "inspect",
		Argv: []string{"sh", "-c", "exit 7"},
	})
	f := finalHold(t, frames)
	if f.Type != "exit" || f.Code != 7 || f.Generation != 1 || f.OperationID != "inspect" ||
		f.ClockReason != "assist window" || !f.OpenBy.Equal(clock.Now().Add(20*time.Minute)) || f.OpenedMS != 1200000 || f.RemainingMS != f.OpenedMS {
		t.Fatal("completed inspection did not report the updated window", f)
	}
}
