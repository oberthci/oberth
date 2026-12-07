package argojob

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHoldClosingTransitionKeepsTerminalReason(t *testing.T) {
	for _, cause := range []string{"release", "failed after budget", "idle expiry"} {
		t.Run(cause, func(t *testing.T) { checkHoldClosingTransition(t, cause) })
	}
}

func checkHoldClosingTransition(t *testing.T, cause string) {
	t.Helper()
	o, _, clock := testHoldOwner(t)
	request := fixRequest(1, "active")
	reason := "hold expired"
	if cause == "idle expiry" {
		clock.advance(21 * time.Minute)
		if !o.expire() {
			t.Fatal("idle expiry did not close")
		}
	} else {
		// Start a real authored command, then keep the loop stopped until the
		// closing transition and its completion are both available.
		o.runtime.command = []string{"sh", "-c", "exec sleep 60"}
		o.rerun = &request
		o.startAuthored(request)
		if o.active == nil {
			t.Fatal("authored command did not start")
		}
		t.Cleanup(o.awaitAuthored)
		if cause == "release" {
			reason = "hold released"
			o.mu.Lock()
			frame := o.releaseLocked(holdRequest{Generation: 1, OperationID: "abandon"})
			o.unlock()
			if frame.Type != "closed" || o.timeLeft() <= 0 {
				t.Fatal("release did not commit with TTL left", frame)
			}
		} else {
			clock.advance(21 * time.Minute)
			_ = o.active.Process.Kill()
		}
		completion := <-o.completed
		// Only completion is ready: done has not been closed by the release
		// transport. This deterministically selects completion before done.
		select {
		case <-o.done:
			t.Fatal("done won before completion")
		default:
		}
		o.completed <- completion
		if code := o.loop(context.Background(), nil, io.Discard); code == 0 {
			t.Fatal("failed authored command became success")
		}
	}
	assertHoldTransitionReceipt(t, o, cause, reason)
	// A later generic end must preserve the cause committed under the lock.
	o.end(nil, "context canceled")
	clock.advance(21 * time.Minute)
	if o.expire() {
		t.Fatal("closed hold committed a second expiry")
	}
	o.mu.Lock()
	o.releaseLocked(holdRequest{Generation: 1, OperationID: "late-release"})
	o.unlock()
	assertHoldTransitionReceipt(t, o, cause, reason)
}

func assertHoldTransitionReceipt(t *testing.T, o *holdOwner, cause, reason string) {
	t.Helper()
	o.saveResult()
	body, err := os.ReadFile(filepath.Join(o.runtime.root, "result.json"))
	var receipt holdTerminalResult
	if err != nil || json.Unmarshal(body, &receipt) != nil || receipt.Reason != reason {
		t.Fatal("closing transition lost terminal reason", reason, string(body), err)
	}
	if cause == "release" && (receipt.Result == nil || receipt.Result.Outcome != "abandoned") {
		t.Fatal("release lost abandoned receipt", string(body))
	}
	if cause != "release" && receipt.Outcome != "expired" {
		t.Fatal("budget exhaustion lost expiry outcome", string(body))
	}
}
