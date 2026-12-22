package argojob

import (
	"fmt"
	"io"
	"testing"
	"time"
	"unicode/utf8"

	argosync "github.com/argoproj/argo-workflows/v4/workflow/sync"
)

// Exercise the owner with a fake clock on every platform, including macOS.
func noticeOwner(t *testing.T, ttl, notice int) (*holdOwner, *holdTestClock) {
	t.Helper()
	clock := newHoldTestClock()
	values := map[string]string{"OBERTH_HOLD_ATTEMPT": "0", "OBERTH_HOLD_LIMIT": "0", "OBERTH_HOLD_TTL": fmt.Sprint(ttl), "OBERTH_HOLD_NOTICE_TTL": fmt.Sprint(notice), "OBERTH_HOLD_POD_UID": "uid", "OBERTH_HOLD_PROTOCOL": "3"}
	r := holdRuntime{root: t.TempDir(), env: func(k string) string { return values[k] }, now: clock.Now, after: clock.After, command: []string{"sh", "-c", "exit 0"}, streams: HoldIO{Out: io.Discard, Err: io.Discard}}
	c, err := r.configuration()
	if err != nil {
		t.Fatal(err)
	}
	o := newHoldOwner(t.Context(), r, c, 7)
	t.Cleanup(o.close)
	o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "readiness", Op: "offer"})
	return o, clock
}

func TestNoticeUnpickedExpiresAndFreesSlot(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	slots := argosync.NewMultiThrottler(1, 0, func(string) {})
	slots.Add("held", 0, clock.Now())
	slots.Add("next", 0, clock.Now())
	if !slots.Admit("held") || slots.Admit("next") {
		t.Fatal("fixture did not occupy slot")
	}
	if o.timeLeft() != 5*time.Minute {
		t.Fatalf("unpicked hold=%s, want notice window", o.timeLeft())
	}
	clock.advance(299 * time.Second)
	if o.expire() {
		t.Fatal("early expiry")
	}
	clock.advance(time.Second)
	if !o.expire() {
		t.Fatal("unpicked hold survived notice window")
	}
	slots.Remove("held")
	if !slots.Admit("next") {
		t.Fatal("expired hold retained slot")
	}
}

func TestNoticePickupAt150ResumeAt400(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	clock.advance(150 * time.Second)
	req := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "claim", Op: "pickup"}
	_, frame, _, _ := o.admit(t.Context(), req)
	if frame.Type != "held" || o.timeLeft() != 30*time.Minute {
		t.Fatal("pickup did not grant full TTL", frame, o.timeLeft())
	}
	for _, elapsed := range []time.Duration{100 * time.Second, 150 * time.Second} {
		clock.advance(elapsed)
		o.runtime.start = startInspection
		child, f, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "work", Op: "exec", Argv: []string{"true"}})
		if child == nil {
			t.Fatal("working hold refused inspection", f)
		}
		<-child.done
		if commandStatus(child.err) != 0 {
			t.Fatal(child.err)
		}
		o.mu.Lock()
		delete(o.children, child.cmd.Process.Pid)
		o.unlock()
		_ = child.out.Close()
		_ = child.detail.Close()
	}
	if o.timeLeft() != 1550*time.Second {
		t.Fatal("inspection renewed first-pickup window", o.timeLeft())
	}
	if o.expire() {
		t.Fatal("picked hold expired before resume")
	}
	req.Op, req.OperationID = "rerun", "resume"
	_, frame, _, _ = o.admit(t.Context(), req)
	if frame.Type != "rerunning" {
		t.Fatal("resume refused", frame)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	result := <-o.completed
	if !o.finishAuthored(t.Context(), result) || o.authoredExit() != 0 {
		t.Fatal("resume did not pass", result)
	}
}

func TestNoticePickupIsOnceAndBounded(t *testing.T) {
	for _, op := range []string{"pickup", "exec", "preview", "capture", "rerun"} {
		t.Run(op, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			clock.advance(150 * time.Second)
			// replyLocked is the shared validation/clock boundary for socket operations.
			o.mu.Lock()
			_ = o.replyLocked(holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "first", Op: op, Argv: []string{"true"}})
			o.unlock()
			if o.timeLeft() != 30*time.Minute {
				t.Fatal("surface did not count", op, o.timeLeft())
			}
			select {
			case <-o.deadlineChanged:
			default:
				t.Fatal("pickup did not rearm expiry timer")
			}
			clock.advance(250 * time.Second)
			o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "second", Op: "pickup"})
			if o.timeLeft() != 1550*time.Second {
				t.Fatal("repeat pickup renewed TTL", o.timeLeft())
			}
			select {
			case <-o.deadlineChanged:
				t.Fatal("repeat pickup rearmed expiry")
			default:
			}
			clock.advance(1550 * time.Second)
			if !o.expire() {
				t.Fatal("picked hold survived full TTL")
			}
		})
	}
}

func TestNoticePickupCannotRevive(t *testing.T) {
	for _, change := range []string{"wrong UID", "stale generation", "expired"} {
		t.Run(change, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			req := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "read", Op: "pickup"}
			switch change {
			case "wrong UID":
				req.UID = "other"
			case "stale generation":
				req.Generation = 2
			case "expired":
				clock.advance(300 * time.Second)
			}
			before := o.timeLeft()
			_, f, _, _ := o.admit(t.Context(), req)
			if o.timeLeft() != before || f.Type == "held" {
				t.Fatal("invalid pickup changed clock", f, o.timeLeft(), before)
			}
		})
	}
}

func TestNoticePickupKeepsAbsoluteCap(t *testing.T) {
	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprint(paused), func(t *testing.T) {
			o, clock := noticeOwner(t, 14400, 300)
			if paused {
				o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "siblings", Op: "pause"})
				clock.advance(time.Hour)
			} else {
				clock.advance(150 * time.Second)
			}
			_, f, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "read", Op: "pickup"})
			if f.Type != "held" || o.timeLeft() != 4*time.Hour-clock.Now().Sub(o.since) {
				t.Fatal("pickup exceeded absolute cap", f, o.timeLeft())
			}
		})
	}
}

func TestNoticeClockReasonsAndShortTTL(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	status := holdRequest{Version: holdProtocol, UID: "uid", Op: "status"}
	check := func(want string) {
		t.Helper()
		_, f, _, _ := o.admit(t.Context(), status)
		if f.ClockReason != want || utf8.RuneCountInString(f.ClockReason) > 40 {
			t.Fatal("wrong clock reason", f)
		}
	}
	check("notice window")
	o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pickup", Generation: 1, OperationID: "read"})
	check("assist window")
	o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "pause", Generation: 1, OperationID: "siblings"})
	check("server wait, 4h cap")
	clock.advance(4 * time.Hour)
	if !o.expire() {
		t.Fatal("pickup bypassed pause cap")
	}
	short, _ := noticeOwner(t, 60, 300)
	if short.timeLeft() != time.Minute {
		t.Fatal("notice exceeded selected TTL cap", short.timeLeft())
	}
}

// A patch-only resume applies before it captures: the first apply grants the
// assist window at the same boundary as pickup, once, and never revives an
// expired hold. A refused exec grants nothing.
func TestNoticePatchOnlyApplyGrantsAssistWindowOnce(t *testing.T) {
	apply := func(o *holdOwner, id string) holdFrame {
		o.mu.Lock()
		defer o.unlock()
		return o.replyLocked(holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: id, Op: "apply"})
	}
	o, clock := noticeOwner(t, 1800, 300)
	o.config.patchOnly = true
	clock.advance(280 * time.Second)
	o.mu.Lock()
	refused := o.replyLocked(holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "exec", Op: "exec", Argv: []string{"true"}})
	o.unlock()
	if refused.Type != "refused" || o.timeLeft() != 20*time.Second {
		t.Fatal("refused patch-only exec granted the assist window", refused, o.timeLeft())
	}
	clock.advance(10 * time.Second)
	if f := apply(o, "patch-1"); f.Type != "" && f.Type != "held" || o.timeLeft() != 30*time.Minute {
		t.Fatal("first apply did not grant the assist window", f, o.timeLeft())
	}
	clock.advance(100 * time.Second)
	if f := apply(o, "patch-2"); f.Type != "" && f.Type != "held" || o.timeLeft() != 30*time.Minute-100*time.Second {
		t.Fatal("repeated apply renewed the window", f, o.timeLeft())
	}
	expired, clock := noticeOwner(t, 1800, 300)
	expired.config.patchOnly = true
	clock.advance(300 * time.Second)
	if f := apply(expired, "late"); f.Type != "closed" || expired.timeLeft() > 0 {
		t.Fatal("apply revived an expired notice window", f, expired.timeLeft())
	}
}
